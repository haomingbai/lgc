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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/resources"
)

type fakeLuogu struct {
	server *httptest.Server

	mu                  sync.Mutex
	lastSubmit          map[string]any
	recordStatus        int32
	recordRequests      int32
	captchaRejects      int32
	captchaFetches      int32
	skipSubmitCaptcha   atomic.Bool
	submitPosts         int32
	loginCaptchaRejects int32
	loginCaptchaFetches int32
	loginPosts          int32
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
		atomic.AddInt32(&fake.loginCaptchaFetches, 1)
		writer.Header().Set("Content-Type", "image/jpeg")
		_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	})
	mux.HandleFunc("/do-auth/password", func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&fake.loginPosts, 1)
		var payload struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Captcha  string `json:"captcha"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if atomic.LoadInt32(&fake.loginCaptchaRejects) > 0 {
			atomic.AddInt32(&fake.loginCaptchaRejects, -1)
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(writer, `{"errorType":"CaptchaChallengeException"}`)
			return
		}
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
				"12": {"id":12,"type":"Cpp14","name":"C++14","disabled":false,"canO2":true,"fileExt":["cpp"]},
				"27": {"id":27,"type":"Cpp20","name":"C++20","disabled":false,"canO2":true,"fileExt":["cpp","cc"]},
				"7": {"id":7,"type":"Python3","name":"Python 3","disabled":false,"canO2":false,"fileExt":"py"}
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
		if fake.skipSubmitCaptcha.Load() {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"rid":123456}`)
			return
		}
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
	mux.HandleFunc("/v1/tools/ocr", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"pages":[{"index":0,"text":"abcd","finish_reason":"stop"}]}`)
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

func (f *fakeLuogu) setSkipSubmitCaptcha(skip bool) {
	f.skipSubmitCaptcha.Store(skip)
}

func (f *fakeLuogu) setLoginCaptchaRejects(count int32) {
	atomic.StoreInt32(&f.loginCaptchaRejects, count)
}

func (f *fakeLuogu) resetCounters() {
	atomic.StoreInt32(&f.captchaFetches, 0)
	atomic.StoreInt32(&f.submitPosts, 0)
	atomic.StoreInt32(&f.loginCaptchaFetches, 0)
	atomic.StoreInt32(&f.loginPosts, 0)
}

func (f *fakeLuogu) challengeFetches() int {
	return int(atomic.LoadInt32(&f.captchaFetches))
}

func (f *fakeLuogu) submitPostsCount() int {
	return int(atomic.LoadInt32(&f.submitPosts))
}

func (f *fakeLuogu) loginPostsCount() int {
	return int(atomic.LoadInt32(&f.loginPosts))
}

func (f *fakeLuogu) loginCaptchaFetchesCount() int {
	return int(atomic.LoadInt32(&f.loginCaptchaFetches))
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

func defaultTestFile(t *testing.T) configuration.File {
	t.Helper()
	registry, err := resources.NewBundledRegistry()
	if err != nil {
		t.Fatalf("NewBundledRegistry: %v", err)
	}
	return configuration.DefaultFile(registry)
}

func writeTestConfig(
	t *testing.T,
	serverURL, configPath, account, language, judgeTimeout string,
) string {
	t.Helper()
	return writeTestConfigWithOCRKey(
		t, serverURL, configPath, account, language, judgeTimeout, "test-api-key",
	)
}

func writeTestConfigWithOCRKey(
	t *testing.T,
	serverURL, configPath, account, language, judgeTimeout, ocrAPIKey string,
) string {
	t.Helper()
	file := defaultTestFile(t)
	file.BaseURL = serverURL
	file.Account = account
	file.Language = language
	file.PollInterval = "10ms"
	file.JudgeTimeout = judgeTimeout
	sessionDirectory := t.TempDir()
	file.SessionDir = sessionDirectory
	ocrConfig := file.PluginConfig[configuration.DefaultCaptchaProviderID]
	setJSONField(t, ocrConfig, "endpoint", serverURL+"/v1/tools/ocr")
	setJSONField(t, ocrConfig, "api_key", ocrAPIKey)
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

func setupCLIEnv(t *testing.T) string {
	t.Helper()
	configDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LGC_PASSWORD", "secret")
	return filepath.Join(configDirectory, "lgc", "config.json")
}

func runCLI(t *testing.T, stdin io.Reader, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code := runWithStreams(ctx, args, stdin, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}
