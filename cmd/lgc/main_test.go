package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
)

type fakeLuogu struct {
	server *httptest.Server

	mu             sync.Mutex
	lastSubmit     map[string]any
	recordStatus   int32
	recordRequests int32
	captchaRejects int32
	captchaFetches int32
	submitPosts    int32
}

func newFakeLuogu(t *testing.T) *fakeLuogu {
	t.Helper()
	fake := &fakeLuogu{recordStatus: 12}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=UTF-8")
		fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
	})
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "text/html; charset=UTF-8")
		fmt.Fprint(writer, `<meta name="csrf-token" content="root-csrf">`)
	})
	mux.HandleFunc("/lg4/captcha", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "image/jpeg")
		_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	})
	mux.HandleFunc("/do-auth/password", func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Captcha  string `json:"captcha"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if payload.Username != "tester" || payload.Password != "secret" || payload.Captcha != "abcd" {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(writer, `{"errorType":"CaptchaChallengeException"}`)
			return
		}
		http.SetCookie(writer, &http.Cookie{Name: "_uid", Value: "1", Path: "/"})
		http.SetCookie(writer, &http.Cookie{Name: "__client_id", Value: "client", Path: "/"})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"username":"tester","locked":false,"syncToken":"sync"}`)
	})
	mux.HandleFunc("/_lfe/config/auth", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{
			"route": {
				"api.problem.submit": "/fe/api/problem/submit/{pid}",
				"api.verify.captcha": "/api/verify/captcha",
				"record.show": "/record/{id}",
				"problem.show": "/problem/{pid}"
			},
			"CodeLanguage": {
				"27": {"id":27,"type":"Cpp20","name":"C++20","disabled":false,"canO2":true},
				"7": {"id":7,"type":"Python3","name":"Python 3","disabled":false,"canO2":false}
			},
			"RecordStatus": {
				"0": {"id":0,"type":"Waiting","name":"Waiting","shortName":"Waiting"},
				"12": {"id":12,"type":"Accepted","name":"Accepted","shortName":"AC"}
			}
		}`)
	})
	mux.HandleFunc("/problem/", func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("_contentOnly") != "1" {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"status":200,"data":{"problem":{
			"pid":"P1001","name":"A+B Problem","difficulty":1,"tags":[1],
			"content":{"name":"A+B Problem","background":"background","description":"description","formatI":"input","formatO":"output","hint":"hint"},
			"samples":[["1 2\n","3\n"]],"limits":{"time":[1000],"memory":[524288]},
			"acceptLanguages":[27],"totalSubmit":10,"totalAccepted":5
		}}}`)
	})
	mux.HandleFunc("/api/verify/captcha", func(writer http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&fake.captchaFetches, 1)
		writer.Header().Set("Content-Type", "image/jpeg")
		_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	})
	mux.HandleFunc("/fe/api/problem/submit/", func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&fake.submitPosts, 1)
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		fake.mu.Lock()
		fake.lastSubmit = payload
		fake.mu.Unlock()
		captcha, _ := payload["captcha"].(string)
		if captcha == "abcd" {
			if remaining := atomic.LoadInt32(&fake.captchaRejects); remaining > 0 {
				atomic.AddInt32(&fake.captchaRejects, -1)
				writer.WriteHeader(http.StatusForbidden)
				writer.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(writer, `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
				return
			}
		}
		if captcha != "abcd" {
			writer.WriteHeader(http.StatusForbidden)
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"rid":123456}`)
	})
	mux.HandleFunc("/record/", func(writer http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&fake.recordRequests, 1)
		writer.Header().Set("Content-Type", "application/json")
		if atomic.LoadInt32(&fake.recordStatus) == 0 {
			_, _ = io.WriteString(writer, `{"status":200,"data":{"record":{
				"id":123456,"status":0,"language":27,"enableO2":true,
				"detail":{"compileResult":{"success":false,"message":null,"opt2":false},
				"judgeResult":{"finishedCaseCount":0,"status":0,"time":0,"memory":0,"score":0}}
			}}}`)
			return
		}
		_, _ = io.WriteString(writer, `{"status":200,"data":{"record":{
			"id":123456,"status":12,"language":27,"enableO2":true,
			"score":100,"time":40,"memory":1024,
			"detail":{"compileResult":{"success":true,"message":null,"opt2":false},
			"judgeResult":{"finishedCaseCount":10,"status":0,"time":0,"memory":0,"score":0,
			"subtasks":[{"id":0,"score":100,"status":12}]}}
		}}}`)
	})
	mux.HandleFunc("/chat/completions", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"choices":[{"message":{"content":"{\"answer\":\"abcd\"}"}}]}`)
	})

	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeLuogu) setRecordStatus(status int32) {
	atomic.StoreInt32(&f.recordStatus, status)
}

func (f *fakeLuogu) recordRequestCount() int {
	return int(atomic.LoadInt32(&f.recordRequests))
}

func (f *fakeLuogu) resetRecordRequests() {
	atomic.StoreInt32(&f.recordRequests, 0)
}

func (f *fakeLuogu) setCaptchaRejects(count int32) {
	atomic.StoreInt32(&f.captchaRejects, count)
}

func (f *fakeLuogu) challengeFetches() int {
	return int(atomic.LoadInt32(&f.captchaFetches))
}

func (f *fakeLuogu) submitPostsCount() int {
	return int(atomic.LoadInt32(&f.submitPosts))
}

func (f *fakeLuogu) lastSubmission(t *testing.T) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastSubmit == nil {
		t.Fatal("no submission was recorded")
	}
	return f.lastSubmit
}

func setJSONField(t *testing.T, config map[string]json.RawMessage, key string, value any) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode %s: %v", key, err)
	}
	config[key] = encoded
}

func writeTestConfig(
	t *testing.T,
	serverURL, configPath, account, language, judgeTimeout string,
) string {
	t.Helper()
	file := configuration.DefaultFile()
	file.BaseURL = serverURL
	file.Account = account
	file.Language = language
	file.PollInterval = "10ms"
	file.JudgeTimeout = judgeTimeout
	sessionDirectory := t.TempDir()
	file.SessionDir = sessionDirectory
	multimodal := file.PluginConfig["lgc.captcha.multimodal"]
	setJSONField(t, multimodal, "endpoint", serverURL+"/chat/completions")
	setJSONField(t, multimodal, "model", "test-model")
	setJSONField(t, multimodal, "api_key_ref", "env:LGC_TEST_API_KEY")
	encoded, err := configuration.Encode(file)
	if err != nil {
		t.Fatalf("encode configuration: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	if err := os.WriteFile(configPath, encoded, 0o600); err != nil {
		t.Fatalf("write configuration: %v", err)
	}
	return sessionDirectory
}

func runCLI(t *testing.T, stdin io.Reader, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code := runWithStreams(ctx, args, stdin, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestCLIEndToEnd(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_TEST_API_KEY", "test-key")
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	sessionDirectory := writeTestConfig(
		t, fake.server.URL, configPath, "config-account-should-lose", "Python 3", "5s",
	)

	// config init writes a fresh file and refuses to overwrite it.
	initPath := filepath.Join(configDirectory, "init.json")
	code, _, stderr := runCLI(t, nil, "config", "init", "--config", initPath, "--json")
	if code != 0 {
		t.Fatalf("config init exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(initPath); err != nil {
		t.Fatalf("config init did not write the file: %v", err)
	}
	code, _, _ = runCLI(t, nil, "config", "init", "--config", initPath, "--json")
	if code != 2 {
		t.Fatalf("second config init exit = %d, want 2", code)
	}

	// The CLI account must override the deliberately wrong configured account.
	code, _, stderr = runCLI(t, nil, "login", "--config", configPath, "--account", "tester", "--json")
	if code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(sessionDirectory, "default.json")); err != nil {
		t.Fatalf("login did not save the profile: %v", err)
	}

	// Anonymous problem fetch works without a saved profile.
	code, stdout, stderr := runCLI(t, nil, "problem", "P1001", "--config", configPath, "--profile", "anonymous", "--json")
	if code != 0 {
		t.Fatalf("anonymous problem exit = %d, stderr = %s", code, stderr)
	}
	var problemResult struct {
		OK   bool `json:"ok"`
		Data struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &problemResult); err != nil {
		t.Fatalf("decode problem result: %v", err)
	}
	if !problemResult.OK || problemResult.Data.ID != "P1001" || problemResult.Data.Name != "A+B Problem" {
		t.Fatalf("problem result = %+v", problemResult)
	}

	// CLI language overrides the configured Python 3; the fake server records
	// the final JSON payload.
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001",
		"--config", configPath,
		"--lang", "C++20",
		"--o2",
		"--code", "int main() {}",
		"--json",
	)
	if code != 0 {
		t.Fatalf("submit exit = %d, stderr = %s", code, stderr)
	}
	var submitResult struct {
		OK   bool `json:"ok"`
		Data struct {
			LanguageID     int    `json:"language_id"`
			Status         int    `json:"status"`
			Verdict        string `json:"verdict"`
			Score          int    `json:"score"`
			SubmitAccepted bool   `json:"submit_accepted"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &submitResult); err != nil {
		t.Fatalf("decode submit result: %v", err)
	}
	if !submitResult.OK || !submitResult.Data.SubmitAccepted ||
		submitResult.Data.LanguageID != 27 || submitResult.Data.Status != 12 ||
		submitResult.Data.Verdict != "Accepted" || submitResult.Data.Score != 100 {
		t.Fatalf("submit result = %+v", submitResult)
	}
	if lang, _ := fake.lastSubmission(t)["lang"].(float64); int(lang) != 27 {
		t.Fatalf("submitted lang = %v, want 27", fake.lastSubmission(t)["lang"])
	}

	// Standard-input source.
	code, _, stderr = runCLI(
		t, strings.NewReader("stdin source"),
		"submit", "P1001", "--config", configPath, "--lang", "C++20",
		"--stdin", "--json",
	)
	if code != 0 {
		t.Fatalf("stdin submit exit = %d, stderr = %s", code, stderr)
	}
	if code, _ := fake.lastSubmission(t)["code"].(string); code != "stdin source" {
		t.Fatalf("stdin source = %q", code)
	}

	// File source.
	sourcePath := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(sourcePath, []byte("file source"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	code, _, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--lang", "C++20",
		"--source", sourcePath, "--json",
	)
	if code != 0 {
		t.Fatalf("file submit exit = %d, stderr = %s", code, stderr)
	}
	if code, _ := fake.lastSubmission(t)["code"].(string); code != "file source" {
		t.Fatalf("file source = %q", code)
	}
}

func TestCLISubmitWaitContracts(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_TEST_API_KEY", "test-key")
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	sessionDirectory := writeTestConfig(
		t, fake.server.URL, configPath, "tester", "C++20", "150ms",
	)

	// Login without --account and submit without --lang exercise the
	// configuration-file defaults.
	code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json")
	if code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(sessionDirectory, "default.json")); err != nil {
		t.Fatalf("login did not save the profile: %v", err)
	}

	// A pending record plus a short judge timeout is a partial success.
	fake.setRecordStatus(0)
	fake.resetRecordRequests()
	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--json",
	)
	if code != 5 {
		t.Fatalf("timeout submit exit = %d, want 5; stderr = %s", code, stderr)
	}
	var timeoutResult struct {
		OK   bool `json:"ok"`
		Data struct {
			RID            string `json:"rid"`
			SubmitAccepted bool   `json:"submit_accepted"`
			Terminal       bool   `json:"terminal"`
		} `json:"data"`
		Error *struct {
			Category string `json:"category"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &timeoutResult); err != nil {
		t.Fatalf("decode timeout result: %v", err)
	}
	if timeoutResult.OK || timeoutResult.Error == nil ||
		timeoutResult.Error.Category != "judge_timeout" {
		t.Fatalf("timeout result = %+v", timeoutResult)
	}
	if timeoutResult.Data.RID == "" || !timeoutResult.Data.SubmitAccepted ||
		timeoutResult.Data.Terminal {
		t.Fatalf("timeout data = %+v", timeoutResult.Data)
	}
	if fake.recordRequestCount() == 0 {
		t.Fatal("timeout observation made no record requests")
	}

	// --no-wait returns the RID without polling.
	fake.setRecordStatus(12)
	fake.resetRecordRequests()
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--no-wait", "--json",
	)
	if code != 0 {
		t.Fatalf("no-wait submit exit = %d, stderr = %s", code, stderr)
	}
	var noWaitResult struct {
		OK   bool `json:"ok"`
		Data struct {
			RID     string `json:"rid"`
			Waiting bool   `json:"waiting"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &noWaitResult); err != nil {
		t.Fatalf("decode no-wait result: %v", err)
	}
	if !noWaitResult.OK || noWaitResult.Data.RID == "" || !noWaitResult.Data.Waiting {
		t.Fatalf("no-wait result = %+v", noWaitResult)
	}
	if fake.recordRequestCount() != 0 {
		t.Fatalf("no-wait made %d record requests", fake.recordRequestCount())
	}

	// Human-readable submit output uses the configured language.
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--code", "int main() {}",
	)
	if code != 0 {
		t.Fatalf("text submit exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "Verdict: Accepted") ||
		!strings.Contains(stdout, "Language: 27") {
		t.Fatalf("text submit output = %q", stdout)
	}

	// Human-readable problem output and --raw both work.
	code, stdout, stderr = runCLI(
		t, nil,
		"problem", "P1001", "--config", configPath, "--profile", "anonymous",
	)
	if code != 0 {
		t.Fatalf("text problem exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "A+B Problem") || !strings.Contains(stdout, "Sample 1 input") {
		t.Fatalf("text problem output = %q", stdout)
	}

	code, stdout, stderr = runCLI(
		t, nil,
		"problem", "P1001", "--config", configPath, "--profile", "anonymous", "--raw",
	)
	if code != 0 {
		t.Fatalf("raw problem exit = %d, stderr = %s", code, stderr)
	}
	var rawResult struct {
		OK   bool `json:"ok"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &rawResult); err != nil {
		t.Fatalf("decode raw problem: %v", err)
	}
	if !rawResult.OK || rawResult.Data.ID != "P1001" {
		t.Fatalf("raw problem result = %+v", rawResult)
	}
}

func TestCLICaptchaRetryConfigWiring(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_TEST_API_KEY", "test-key")
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	writeTestConfig(t, fake.server.URL, configPath, "tester", "C++20", "5s")
	if code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json"); code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}

	// The generated configuration requests two submission CAPTCHA retries.
	// Reject the first solved retry; a client that ignored captcha_retries
	// would stop after one retry and fail this submission.
	fake.setCaptchaRejects(1)
	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--json",
	)
	if code != 0 {
		t.Fatalf("submit exit = %d, stderr = %s", code, stderr)
	}
	var result struct {
		OK   bool `json:"ok"`
		Data struct {
			Status  int    `json:"status"`
			Verdict string `json:"verdict"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if !result.OK || result.Data.Status != 12 || result.Data.Verdict != "Accepted" {
		t.Fatalf("result = %+v", result)
	}
	if got := fake.challengeFetches(); got != 2 {
		t.Fatalf("challenge fetches = %d, want 2", got)
	}
	if got := fake.submitPostsCount(); got != 3 {
		t.Fatalf("submit posts = %d, want 3", got)
	}
}
