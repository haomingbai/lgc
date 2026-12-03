package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

// loginData is the safe result of a successful login.
type loginData struct {
	Account string `json:"account"`
	Profile string `json:"profile"`
	Locked  bool   `json:"locked,omitempty"`
}

// logoutData is the safe result of deleting a saved session snapshot.
type logoutData struct {
	Profile string `json:"profile"`
	Deleted bool   `json:"deleted"`
}

// submitData is the safe result of a submission and optional observation.
type submitData struct {
	ProblemID         string `json:"problem_id"`
	RID               string `json:"rid,omitempty"`
	SubmitAccepted    bool   `json:"submit_accepted"`
	LanguageID        int    `json:"language_id,omitempty"`
	O2Requested       bool   `json:"o2_requested"`
	O2Effective       bool   `json:"o2_effective"`
	Status            int    `json:"status"`
	Verdict           string `json:"verdict,omitempty"`
	Terminal          bool   `json:"terminal"`
	Waiting           bool   `json:"waiting,omitempty"`
	CompileSuccess    bool   `json:"compile_success,omitempty"`
	Score             int    `json:"score,omitempty"`
	TimeMS            int    `json:"time_ms,omitempty"`
	MemoryKB          int    `json:"memory_kb,omitempty"`
	FinishedCaseCount int    `json:"finished_case_count,omitempty"`
}

// problemContentData is the safe problem statement representation.
type problemContentData struct {
	Background   string `json:"background,omitempty"`
	Description  string `json:"description,omitempty"`
	InputFormat  string `json:"input_format,omitempty"`
	OutputFormat string `json:"output_format,omitempty"`
	Hint         string `json:"hint,omitempty"`
}

// problemSampleData is one problem sample pair.
type problemSampleData struct {
	Input  string `json:"input"`
	Output string `json:"output"`
}

// problemLimitsData contains the per-test time and memory bounds.
type problemLimitsData struct {
	TimeMS   []int `json:"time_ms,omitempty"`
	MemoryKB []int `json:"memory_kb,omitempty"`
}

// problemData is the safe problem result representation.
type problemData struct {
	ID              string              `json:"id"`
	Name            string              `json:"name,omitempty"`
	Difficulty      int                 `json:"difficulty,omitempty"`
	Tags            []int               `json:"tags,omitempty"`
	Content         *problemContentData `json:"content,omitempty"`
	Samples         []problemSampleData `json:"samples,omitempty"`
	Limits          *problemLimitsData  `json:"limits,omitempty"`
	AcceptLanguages []int               `json:"accept_languages,omitempty"`
	TotalSubmit     int                 `json:"total_submit,omitempty"`
	TotalAccepted   int                 `json:"total_accepted,omitempty"`
}

// configInitData is the result of writing the default configuration.
type configInitData struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

// configPathData is the resolved configuration path.
type configPathData struct {
	Path string `json:"path"`
}

// helpData is the help text result.
type helpData struct {
	Topic string `json:"topic,omitempty"`
	Text  string `json:"text"`
}

// versionData is the version result.
type versionData struct {
	Version string `json:"version"`
}

func (e *Executor) run(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	switch bundle.Invocation.Command {
	case arguments.CommandLogin:
		return e.login(ctx, bundle)
	case arguments.CommandLogout:
		return e.logout(ctx, bundle)
	case arguments.CommandSubmit:
		return e.submit(ctx, bundle)
	case arguments.CommandProblem:
		return e.problem(ctx, bundle)
	case arguments.CommandConfigInit:
		return e.configInit(bundle)
	case arguments.CommandConfigShow:
		return e.configShow(bundle)
	case arguments.CommandConfigPath:
		return e.configPath(bundle)
	case arguments.CommandHelp:
		return e.help(bundle)
	case arguments.CommandVersion:
		return e.version(), nil
	default:
		return nil, internalError("unsupported command %q", bundle.Invocation.Command)
	}
}

func (e *Executor) login(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	invocation := bundle.Invocation
	account := invocation.Account
	if !invocation.AccountSet {
		account = bundle.Configuration.Account
	}
	account = strings.TrimSpace(account)
	if account == "" {
		return nil, usageError(
			"login requires an account: pass --account or set account in the configuration",
		)
	}
	if bundle.LuoguSession == nil || bundle.SessionStore == nil {
		return nil, internalError("login resources are incomplete")
	}

	profile := bundle.Configuration.Profile

	password, err := e.readPassword(invocation)
	if err != nil {
		return nil, err
	}
	e.progress("logging in as %s", account)

	credentials := session.Credentials{Account: account, Password: password}
	err = bundle.LuoguSession.Login(ctx, credentials)
	credentials.Password = ""
	password = ""
	if err != nil {
		return nil, err
	}

	envelope, err := session.EncodeSessionSnapshot(bundle.LuoguSession.Snapshot())
	if err != nil {
		return nil, internalError("encode session snapshot: %v", err)
	}
	if err := bundle.SessionStore.Save(ctx, profile, envelope); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, "save session snapshot", err)
	}

	data := loginData{Account: account, Profile: profile}
	if user, ok := bundle.LuoguSession.User(); ok {
		if user.Account != "" {
			data.Account = user.Account
		}
		data.Locked = user.Locked
	}
	return data, nil
}

func (e *Executor) logout(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	if bundle.SessionStore == nil {
		return nil, internalError("logout resources are incomplete")
	}
	profile := bundle.Configuration.Profile
	if err := bundle.SessionStore.Delete(ctx, profile); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, "delete session snapshot", err)
	}
	return logoutData{Profile: profile, Deleted: true}, nil
}

func (e *Executor) submit(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	invocation := bundle.Invocation
	if bundle.SubmissionBuilder == nil ||
		bundle.SubmissionExecutor == nil ||
		bundle.LuoguSession == nil {
		return nil, internalError("submit resources are incomplete")
	}

	language := invocation.Language
	if !invocation.LanguageSet {
		language = bundle.Configuration.DefaultLanguage
	}
	built, err := bundle.SubmissionBuilder.Build(submission.SubmissionInput{
		Problem:           domain.Problem{ID: invocation.ProblemID},
		RequestedLanguage: language,
		Code:              bundle.SourceText,
		RequestO2:         invocation.RequestO2,
	})
	if err != nil {
		return nil, err
	}

	e.progress("submitting %s", invocation.ProblemID)
	receipt, executeErr := bundle.SubmissionExecutor.Execute(
		ctx,
		bundle.LuoguSession,
		built,
	)
	if executeErr != nil {
		// Cookies may rotate during the exchange even when it fails.
		e.saveSession(ctx, bundle)
		return nil, executeErr
	}

	data := submitData{
		ProblemID:      invocation.ProblemID,
		RID:            receipt.RID,
		SubmitAccepted: true,
		LanguageID:     int(built.LanguageID),
		O2Requested:    invocation.RequestO2,
	}

	wait := true
	if invocation.WaitSet {
		wait = invocation.Wait
	}
	if !wait || bundle.JudgeObserver == nil {
		data.Waiting = bundle.JudgeObserver != nil
		e.saveSession(ctx, bundle)
		return data, nil
	}

	e.progress("waiting for judge result")
	record, observeErr := bundle.JudgeObserver.Observe(ctx, receipt.RID)
	applyRecord(&data, record)
	e.saveSession(ctx, bundle)
	if observeErr != nil {
		// A judge timeout is a partial success: the RID is still reported.
		return data, observeErr
	}
	return data, nil
}

func applyRecord(data *submitData, record judge.JudgeRecord) {
	if record.RID != "" && data.RID == "" {
		data.RID = record.RID
	}
	if record.LanguageID != 0 {
		data.LanguageID = int(record.LanguageID)
	}
	data.O2Effective = record.EnableO2
	data.Status = record.Status.ID
	data.Verdict = record.Status.Name
	if data.Verdict == "" {
		data.Verdict = record.Status.Short
	}
	data.Terminal = record.Status.Terminal
	data.CompileSuccess = record.Compile.Success
	data.Score = record.Judge.Score
	data.TimeMS = record.Judge.Time
	data.MemoryKB = record.Judge.Memory
	data.FinishedCaseCount = record.Judge.FinishedCaseCount
}

func (e *Executor) saveSession(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) {
	if bundle.LuoguSession == nil || bundle.SessionStore == nil {
		return
	}
	envelope, err := session.EncodeSessionSnapshot(bundle.LuoguSession.Snapshot())
	if err != nil {
		e.warning("could not encode the session snapshot: %v", err)
		return
	}
	if err := bundle.SessionStore.Save(
		ctx,
		bundle.Configuration.Profile,
		envelope,
	); err != nil {
		e.warning("could not save the session snapshot: %v", err)
	}
}

func (e *Executor) problem(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	if bundle.ProblemLoader == nil {
		return nil, internalError("problem resources are incomplete")
	}
	e.progress("fetching problem %s", bundle.Invocation.ProblemID)
	loaded, err := bundle.ProblemLoader.Load(ctx, bundle.Invocation.ProblemID)
	if err != nil {
		return nil, err
	}
	return problemDataFrom(loaded), nil
}

func problemDataFrom(value domain.Problem) problemData {
	data := problemData{
		ID:            value.ID,
		Name:          value.Name,
		Difficulty:    value.Difficulty,
		Tags:          append([]int(nil), value.Tags...),
		TotalSubmit:   value.TotalSubmit,
		TotalAccepted: value.TotalAccepted,
	}
	if value.Content != nil {
		data.Content = &problemContentData{
			Background:   value.Content.Background,
			Description:  value.Content.Description,
			InputFormat:  value.Content.InputFormat,
			OutputFormat: value.Content.OutputFormat,
			Hint:         value.Content.Hint,
		}
	}
	for _, sample := range value.Samples {
		data.Samples = append(data.Samples, problemSampleData{
			Input:  sample.Input,
			Output: sample.Output,
		})
	}
	if len(value.Limits.TimeMS) > 0 || len(value.Limits.MemoryKB) > 0 {
		data.Limits = &problemLimitsData{
			TimeMS:   append([]int(nil), value.Limits.TimeMS...),
			MemoryKB: append([]int(nil), value.Limits.MemoryKB...),
		}
	}
	for _, languageID := range value.AcceptLanguages {
		data.AcceptLanguages = append(data.AcceptLanguages, int(languageID))
	}
	return data
}

func (e *Executor) configInit(
	bundle *resources.ExecutionResources,
) (any, error) {
	path := bundle.Configuration.Path
	if path == "" {
		resolved, err := configuration.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = resolved
	}

	encoded, err := configuration.Encode(configuration.DefaultFile())
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, domain.Wrap(domain.ErrUsage, "create configuration directory", err)
	}

	flags := os.O_WRONLY | os.O_CREATE
	if bundle.Invocation.ConfigForce {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	fileHandle, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, usageError(
				"configuration file already exists: %s (use --force to overwrite)",
				path,
			)
		}
		return nil, domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if _, err := fileHandle.Write(encoded); err != nil {
		_ = fileHandle.Close()
		return nil, domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if err := fileHandle.Close(); err != nil {
		return nil, domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	return configInitData{Path: path, Created: true}, nil
}

func (e *Executor) configShow(
	bundle *resources.ExecutionResources,
) (any, error) {
	encoded, err := configuration.Encode(
		configuration.EffectiveFile(bundle.Configuration),
	)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSpace(encoded)), nil
}

func (e *Executor) configPath(
	bundle *resources.ExecutionResources,
) (any, error) {
	path := bundle.Configuration.Path
	if path == "" {
		resolved, err := configuration.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = resolved
	}
	return configPathData{Path: path}, nil
}

func (e *Executor) help(bundle *resources.ExecutionResources) (any, error) {
	topic := bundle.Invocation.HelpTopic
	return helpData{
		Topic: string(topic),
		Text:  arguments.HelpText(topic),
	}, nil
}

func (e *Executor) version() versionData {
	return versionData{Version: Version}
}

func usageError(format string, args ...any) error {
	return domain.Wrap(domain.ErrUsage, "executor", fmt.Errorf(format, args...))
}

func internalError(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
