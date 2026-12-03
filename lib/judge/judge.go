// Package judge owns judge-record acquisition, reduction, and observation.
package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
)

// RecordUpdate is an advisory update supplied by an optional provider.
type RecordUpdate = domain.RecordUpdate

// CompileResult is the safe compile portion of a judge record.
type CompileResult struct {
	Success bool
	Message string
	O2      bool
}

// JudgeResult is the safe case-progress portion of a judge record.
type JudgeResult struct {
	FinishedCaseCount int
	Status            int
	Time              int
	Memory            int
	Score             int
	Subtasks          []any
}

// JudgeRecord is one coherent judge-record view.
type JudgeRecord struct {
	RID        string
	Status     domain.RecordStatus
	LanguageID domain.LanguageID
	EnableO2   bool
	Compile    CompileResult
	Judge      JudgeResult
	ReceivedAt time.Time
}

// ObservationPolicy bounds polling and total observation time.
type ObservationPolicy struct {
	InitialPollDelay time.Duration
	MaxPollDelay     time.Duration
	PollTimeout      time.Duration
}

// JudgeObserver acquires records, merges updates, and polls to terminality.
type JudgeObserver struct {
	session      *session.LuoguSession
	catalog      *config.Catalog
	recordRoute  string
	updateSource port.RecordUpdateSource
	policy       ObservationPolicy
}

// NewJudgeObserver creates an observer from one runtime route snapshot.
func NewJudgeObserver(
	session *session.LuoguSession,
	catalog *config.Catalog,
	recordRoute string,
	updateSource port.RecordUpdateSource,
	policy ObservationPolicy,
) *JudgeObserver {
	return &JudgeObserver{
		session:      session,
		catalog:      catalog,
		recordRoute:  recordRoute,
		updateSource: updateSource,
		policy:       policy,
	}
}

var (
	errMissingSession   = errors.New("judge observer has no session")
	errMissingCatalog   = errors.New("judge observer has no runtime catalog")
	errMissingRID       = errors.New("judge observation requires a record id")
	errEmptyRoute       = errors.New("record route template is empty")
	errInvalidRoute     = errors.New("record route is not a same-origin path")
	errMissingRecord    = errors.New("record envelope has no data.record")
	errMissingStatus    = errors.New("record has no judge status")
	errEnvelopeStatus   = errors.New("record envelope reported an error status")
	errErrorTemplate    = errors.New("record endpoint returned an error template")
	errRecordIDMismatch = errors.New("record id does not match the observed rid")
	errRIDMismatch      = errors.New("record data belongs to another rid")
)

// Observe returns a terminal record or the latest record with a timeout error.
//
// The first canonical read happens immediately; later reads use bounded
// exponential backoff with jitter. Pushed updates are advisory and never
// replace canonical polling as the source of truth.
func (o *JudgeObserver) Observe(
	ctx context.Context,
	rid string,
) (JudgeRecord, error) {
	if o == nil || o.session == nil {
		return JudgeRecord{}, domain.Wrap(
			domain.ErrUnauthenticated, "observe judge record", errMissingSession,
		)
	}
	if o.catalog == nil {
		return JudgeRecord{}, domain.Wrap(
			domain.ErrMalformedUpstream, "observe judge record", errMissingCatalog,
		)
	}
	rid = strings.TrimSpace(rid)
	if rid == "" {
		return JudgeRecord{}, domain.Wrap(
			domain.ErrMalformedUpstream, "observe judge record", errMissingRID,
		)
	}
	route, err := expandRecordRoute(o.recordRoute, rid)
	if err != nil {
		return JudgeRecord{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	parent := ctx
	var cancel context.CancelFunc
	observeCtx := ctx
	if o.policy.PollTimeout > 0 {
		observeCtx, cancel = context.WithTimeout(ctx, o.policy.PollTimeout)
	} else {
		observeCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	reducer := NewRecordReducer()
	var updates <-chan domain.RecordUpdate
	updatesStarted := false
	startUpdates := func() {
		if updatesStarted || o.updateSource == nil {
			return
		}
		updatesStarted = true
		channel, err := o.updateSource.Follow(observeCtx, rid)
		if err != nil {
			// An unavailable advisory source never stops canonical polling.
			return
		}
		updates = channel
	}

	terminal, err := o.refresh(observeCtx, route, rid, reducer)
	if err != nil {
		if fatalObservationError(err) {
			return reducedRecord(reducer, rid), err
		}
	} else {
		if terminal {
			return reducedRecord(reducer, rid), nil
		}
		startUpdates()
	}

	delay := o.initialDelay()
	maximum := o.maxDelay(delay)
	timer := time.NewTimer(jitterDuration(delay))
	defer timer.Stop()

	for {
		select {
		case <-observeCtx.Done():
			return completionResult(parent, reducer, rid)
		case update, ok := <-updates:
			if !ok {
				// A closed channel ends the advisory subscription; polling
				// continues and a later canonical read restores the truth.
				updates = nil
				continue
			}
			_ = reducer.ApplyUpdate(update)
		case <-timer.C:
			terminal, err = o.refresh(observeCtx, route, rid, reducer)
			if err != nil {
				if fatalObservationError(err) {
					return reducedRecord(reducer, rid), err
				}
				if observeCtx.Err() != nil {
					return completionResult(parent, reducer, rid)
				}
			} else if terminal {
				return reducedRecord(reducer, rid), nil
			} else {
				startUpdates()
			}
			delay = nextDelay(delay, maximum)
			timer.Reset(jitterDuration(delay))
		}
	}
}

// refresh reads and classifies one canonical snapshot.
func (o *JudgeObserver) refresh(
	ctx context.Context,
	route string,
	rid string,
	reducer *RecordReducer,
) (bool, error) {
	record, err := o.readRecord(ctx, route, rid)
	if err != nil {
		return false, err
	}
	status, found := o.catalog.RecordStatus(record.Status.ID)
	if !found {
		return false, domain.Wrap(
			domain.ErrMalformedUpstream,
			"classify judge record",
			fmt.Errorf("unknown record status %d", record.Status.ID),
		)
	}
	record.Status = status
	if err := reducer.ApplySnapshot(record); err != nil {
		return false, err
	}
	return status.Terminal, nil
}

// readRecord performs one bounded canonical record request. A 403 triggers at
// most one CSRF refresh and one replay, which is safe for an idempotent GET.
func (o *JudgeObserver) readRecord(
	ctx context.Context,
	route string,
	rid string,
) (JudgeRecord, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			o.session.ClearCSRF()
		}
		csrf, err := o.session.EnsureCSRF(ctx)
		if err != nil {
			return JudgeRecord{}, fmt.Errorf("fetch record CSRF token: %w", err)
		}
		header := make(http.Header)
		header.Set("Accept", "application/json, text/plain, */*")
		header.Set("X-Requested-With", "XMLHttpRequest")
		header.Set("X-Lentille-Request", "content-only")
		if referer := siteReferer(o.session.BaseURL()); referer != "" {
			header.Set("Referer", referer)
		}
		if csrf != "" {
			header.Set("X-CSRF-Token", csrf)
		}
		response, err := o.session.Do(ctx, port.AuthorizedRequest{
			Method: http.MethodGet,
			Path:   route,
			Header: header,
		})
		if err != nil {
			return JudgeRecord{}, fmt.Errorf("fetch judge record: %w", err)
		}
		switch response.StatusCode {
		case http.StatusOK:
			record, err := parseRecord(response.Body, rid)
			if err != nil {
				return JudgeRecord{}, domain.Wrap(
					domain.ErrMalformedUpstream, "parse judge record", err,
				)
			}
			return record, nil
		case http.StatusUnauthorized:
			return JudgeRecord{}, domain.Wrap(
				domain.ErrUnauthenticated,
				"fetch judge record",
				fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
			)
		case http.StatusForbidden:
			lastErr = domain.Wrap(
				domain.ErrUnauthenticated,
				"fetch judge record",
				fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
			)
			continue
		default:
			return JudgeRecord{}, domain.Wrap(
				nil,
				"fetch judge record",
				fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
			)
		}
	}
	return JudgeRecord{}, lastErr
}

// recordPayload is the verified data.record shape.
type recordPayload struct {
	ID       json.RawMessage `json:"id"`
	Status   *int            `json:"status"`
	Language int             `json:"language"`
	EnableO2 bool            `json:"enableO2"`
	// The terminal record aggregates score/time/memory at the top level while
	// detail.judgeResult repeats them only for some problems. Both observed
	// shapes are accepted; top-level values are the fallback.
	Score  int           `json:"score"`
	Time   int           `json:"time"`
	Memory int           `json:"memory"`
	Detail *recordDetail `json:"detail"`
}

type recordDetail struct {
	CompileResult *compilePayload `json:"compileResult"`
	JudgeResult   *judgePayload   `json:"judgeResult"`
}

type compilePayload struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Opt2    bool   `json:"opt2"`
}

type judgePayload struct {
	FinishedCaseCount int             `json:"finishedCaseCount"`
	Status            int             `json:"status"`
	Time              int             `json:"time"`
	Memory            int             `json:"memory"`
	Score             int             `json:"score"`
	Subtasks          json.RawMessage `json:"subtasks"`
}

// parseRecord decodes one Lentille record envelope. The top-level status is the
// envelope status; only data.record.status controls observation.
func parseRecord(body []byte, rid string) (JudgeRecord, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return JudgeRecord{}, errors.New("empty response body")
	}
	var envelope struct {
		Status   *int   `json:"status"`
		Template string `json:"template"`
		Data     *struct {
			Record *recordPayload `json:"record"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return JudgeRecord{}, fmt.Errorf("decode envelope: %w", err)
	}
	if envelope.Template == "error" {
		return JudgeRecord{}, errErrorTemplate
	}
	if envelope.Status != nil && *envelope.Status != http.StatusOK {
		return JudgeRecord{}, fmt.Errorf(
			"%w: %d", errEnvelopeStatus, *envelope.Status,
		)
	}
	if envelope.Data == nil || envelope.Data.Record == nil {
		return JudgeRecord{}, errMissingRecord
	}
	payload := envelope.Data.Record
	if payload.Status == nil {
		return JudgeRecord{}, errMissingStatus
	}
	if len(bytes.TrimSpace(payload.ID)) > 0 {
		id, err := decodeIdentifier(payload.ID)
		if err != nil {
			return JudgeRecord{}, fmt.Errorf("decode record id: %w", err)
		}
		if id != "" && id != rid {
			return JudgeRecord{}, errRecordIDMismatch
		}
	}
	record := JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: *payload.Status},
		LanguageID: domain.LanguageID(payload.Language),
		EnableO2:   payload.EnableO2,
		Judge: JudgeResult{
			Score:  payload.Score,
			Time:   payload.Time,
			Memory: payload.Memory,
		},
		ReceivedAt: time.Now().UTC(),
	}
	if payload.Detail == nil {
		return record, nil
	}
	if compile := payload.Detail.CompileResult; compile != nil {
		record.Compile = CompileResult{
			Success: compile.Success,
			Message: compile.Message,
			O2:      compile.Opt2,
		}
	}
	if judge := payload.Detail.JudgeResult; judge != nil {
		record.Judge = JudgeResult{
			FinishedCaseCount: judge.FinishedCaseCount,
			Status:            judge.Status,
			Time:              judge.Time,
			Memory:            judge.Memory,
			Score:             judge.Score,
		}
		// Prefer the detailed values when present, but keep the top-level
		// aggregate when the detail section leaves them at zero.
		if record.Judge.Time == 0 {
			record.Judge.Time = payload.Time
		}
		if record.Judge.Memory == 0 {
			record.Judge.Memory = payload.Memory
		}
		if record.Judge.Score == 0 {
			record.Judge.Score = payload.Score
		}
		if raw := bytes.TrimSpace(judge.Subtasks); len(raw) > 0 &&
			!bytes.Equal(raw, []byte("null")) {
			var subtasks []any
			if err := json.Unmarshal(raw, &subtasks); err != nil {
				return JudgeRecord{}, fmt.Errorf("decode subtasks: %w", err)
			}
			record.Judge.Subtasks = subtasks
		}
	}
	return record, nil
}

// RecordReducer merges canonical snapshots and advisory updates.
type RecordReducer struct {
	mu      sync.Mutex
	rid     string
	record  JudgeRecord
	hasData bool
}

// NewRecordReducer creates an empty reducer.
func NewRecordReducer() *RecordReducer {
	return &RecordReducer{}
}

// ApplySnapshot applies one canonical record snapshot.
//
// A canonical snapshot replaces prior snapshot-derived fields. A snapshot that
// would move an already terminal record back to a non-terminal status is
// ignored so that a verdict never regresses.
func (r *RecordReducer) ApplySnapshot(record JudgeRecord) error {
	if strings.TrimSpace(record.RID) == "" {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record snapshot", errMissingRID,
		)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rid != "" && record.RID != r.rid {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record snapshot", errRIDMismatch,
		)
	}
	if r.hasData && r.record.Status.Terminal && !record.Status.Terminal {
		return nil
	}
	r.rid = record.RID
	r.record = cloneRecord(record)
	r.hasData = true
	return nil
}

// ApplyUpdate applies one advisory record update.
//
// Updates for another RID are rejected. An update older than the current
// snapshot is ignored. A terminal status is never overwritten.
func (r *RecordReducer) ApplyUpdate(update RecordUpdate) error {
	patch, err := parseRecordUpdate(update)
	if err != nil {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record update", err,
		)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rid != "" && patch.rid != r.rid {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record update", errRIDMismatch,
		)
	}
	if r.hasData && !update.ReceivedAt.IsZero() &&
		update.ReceivedAt.Before(r.record.ReceivedAt) {
		return nil
	}
	if r.rid == "" {
		r.rid = patch.rid
	}
	if !r.hasData {
		r.record = JudgeRecord{RID: patch.rid}
		r.hasData = true
	}
	applyRecordPatch(&r.record, patch)
	if update.ReceivedAt.After(r.record.ReceivedAt) {
		r.record.ReceivedAt = update.ReceivedAt
	}
	return nil
}

// Snapshot returns one coherent reduced record.
func (r *RecordReducer) Snapshot() JudgeRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.hasData {
		if r.rid == "" {
			return JudgeRecord{}
		}
		return JudgeRecord{RID: r.rid}
	}
	return cloneRecord(r.record)
}

// Field keys accepted in RecordUpdate.Fields. A provider may deliver the
// record object's top-level keys or an explicitly nested detail key.
type compilePatch struct {
	success *bool
	message *string
	o2      *bool
}

type judgePatch struct {
	finishedCaseCount *int
	status            *int
	time              *int
	memory            *int
	score             *int
	subtasks          *[]any
}

type recordPatch struct {
	rid      string
	status   *int
	language *int
	enableO2 *bool
	compile  *compilePatch
	judge    *judgePatch
}

type compileUpdate struct {
	Success *bool   `json:"success"`
	Message *string `json:"message"`
	Opt2    *bool   `json:"opt2"`
}

type judgeUpdate struct {
	FinishedCaseCount *int            `json:"finishedCaseCount"`
	Status            *int            `json:"status"`
	Time              *int            `json:"time"`
	Memory            *int            `json:"memory"`
	Score             *int            `json:"score"`
	Subtasks          json.RawMessage `json:"subtasks"`
}

func parseRecordUpdate(update RecordUpdate) (recordPatch, error) {
	rid := strings.TrimSpace(update.RID)
	if rid == "" {
		return recordPatch{}, errMissingRID
	}
	patch := recordPatch{rid: rid}
	for key, raw := range update.Fields {
		value := bytes.TrimSpace(raw)
		if len(value) == 0 {
			continue
		}
		switch key {
		case "id":
			id, err := decodeIdentifier(value)
			if err != nil {
				return recordPatch{}, fmt.Errorf("decode id: %w", err)
			}
			if id != "" && id != rid {
				return recordPatch{}, errRecordIDMismatch
			}
		case "status":
			number, err := decodeInt(value)
			if err != nil {
				return recordPatch{}, fmt.Errorf("decode status: %w", err)
			}
			patch.status = &number
		case "language":
			number, err := decodeInt(value)
			if err != nil {
				return recordPatch{}, fmt.Errorf("decode language: %w", err)
			}
			patch.language = &number
		case "enableO2":
			var enabled bool
			if err := json.Unmarshal(value, &enabled); err != nil {
				return recordPatch{}, fmt.Errorf("decode enableO2: %w", err)
			}
			patch.enableO2 = &enabled
		case "detail":
			var detail struct {
				CompileResult *compileUpdate `json:"compileResult"`
				JudgeResult   *judgeUpdate   `json:"judgeResult"`
			}
			if err := json.Unmarshal(value, &detail); err != nil {
				return recordPatch{}, fmt.Errorf("decode detail: %w", err)
			}
			if detail.CompileResult != nil {
				patch.compile = mergeCompilePatch(
					patch.compile, compilePatchFrom(detail.CompileResult),
				)
			}
			if detail.JudgeResult != nil {
				judge, err := judgePatchFrom(detail.JudgeResult)
				if err != nil {
					return recordPatch{}, fmt.Errorf("decode judge result: %w", err)
				}
				patch.judge = mergeJudgePatch(patch.judge, judge)
			}
		case "compileResult", "detail.compileResult":
			var payload compileUpdate
			if err := json.Unmarshal(value, &payload); err != nil {
				return recordPatch{}, fmt.Errorf("decode compile result: %w", err)
			}
			patch.compile = mergeCompilePatch(patch.compile, compilePatchFrom(&payload))
		case "judgeResult", "detail.judgeResult":
			var payload judgeUpdate
			if err := json.Unmarshal(value, &payload); err != nil {
				return recordPatch{}, fmt.Errorf("decode judge result: %w", err)
			}
			judge, err := judgePatchFrom(&payload)
			if err != nil {
				return recordPatch{}, fmt.Errorf("decode judge result: %w", err)
			}
			patch.judge = mergeJudgePatch(patch.judge, judge)
		}
	}
	return patch, nil
}

func compilePatchFrom(update *compileUpdate) *compilePatch {
	return &compilePatch{
		success: update.Success,
		message: update.Message,
		o2:      update.Opt2,
	}
}

func judgePatchFrom(update *judgeUpdate) (*judgePatch, error) {
	patch := &judgePatch{
		finishedCaseCount: update.FinishedCaseCount,
		status:            update.Status,
		time:              update.Time,
		memory:            update.Memory,
		score:             update.Score,
	}
	raw := bytes.TrimSpace(update.Subtasks)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return patch, nil
	}
	var subtasks []any
	if err := json.Unmarshal(raw, &subtasks); err != nil {
		return nil, fmt.Errorf("decode subtasks: %w", err)
	}
	if subtasks == nil {
		subtasks = []any{}
	}
	patch.subtasks = &subtasks
	return patch, nil
}

func mergeCompilePatch(dst, src *compilePatch) *compilePatch {
	if dst == nil {
		return src
	}
	if src == nil {
		return dst
	}
	if src.success != nil {
		dst.success = src.success
	}
	if src.message != nil {
		dst.message = src.message
	}
	if src.o2 != nil {
		dst.o2 = src.o2
	}
	return dst
}

func mergeJudgePatch(dst, src *judgePatch) *judgePatch {
	if dst == nil {
		return src
	}
	if src == nil {
		return dst
	}
	if src.finishedCaseCount != nil {
		dst.finishedCaseCount = src.finishedCaseCount
	}
	if src.status != nil {
		dst.status = src.status
	}
	if src.time != nil {
		dst.time = src.time
	}
	if src.memory != nil {
		dst.memory = src.memory
	}
	if src.score != nil {
		dst.score = src.score
	}
	if src.subtasks != nil {
		dst.subtasks = src.subtasks
	}
	return dst
}

func applyRecordPatch(record *JudgeRecord, patch recordPatch) {
	if patch.status != nil && !record.Status.Terminal {
		if *patch.status != record.Status.ID {
			record.Status = domain.RecordStatus{ID: *patch.status}
		}
	}
	if patch.language != nil {
		record.LanguageID = domain.LanguageID(*patch.language)
	}
	if patch.enableO2 != nil {
		record.EnableO2 = *patch.enableO2
	}
	if patch.compile != nil {
		if patch.compile.success != nil {
			record.Compile.Success = *patch.compile.success
		}
		if patch.compile.message != nil {
			record.Compile.Message = *patch.compile.message
		}
		if patch.compile.o2 != nil {
			record.Compile.O2 = *patch.compile.o2
		}
	}
	if patch.judge != nil {
		if patch.judge.finishedCaseCount != nil {
			record.Judge.FinishedCaseCount = *patch.judge.finishedCaseCount
		}
		if patch.judge.status != nil {
			record.Judge.Status = *patch.judge.status
		}
		if patch.judge.time != nil {
			record.Judge.Time = *patch.judge.time
		}
		if patch.judge.memory != nil {
			record.Judge.Memory = *patch.judge.memory
		}
		if patch.judge.score != nil {
			record.Judge.Score = *patch.judge.score
		}
		if patch.judge.subtasks != nil {
			record.Judge.Subtasks = cloneSubtasks(*patch.judge.subtasks)
		}
	}
}

func expandRecordRoute(template, rid string) (string, error) {
	path := strings.TrimSpace(template)
	if path == "" {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve record route", errEmptyRoute,
		)
	}
	escaped := url.PathEscape(rid)
	path = strings.ReplaceAll(path, "{rid}", escaped)
	path = strings.ReplaceAll(path, "{id}", escaped)
	if !validRequestPath(path) {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve record route", errInvalidRoute,
		)
	}
	return path, nil
}

func validRequestPath(path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return false
	}
	if strings.ContainsAny(path, "\\\r\n") {
		return false
	}
	parsed, err := url.Parse(path)
	if err != nil {
		return false
	}
	return parsed.Scheme == "" && parsed.Host == "" && parsed.User == nil
}

func siteReferer(baseURL string) string {
	origin := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if origin == "" {
		return ""
	}
	return origin + "/"
}

// decodeIdentifier accepts the numeric or string form of a record identifier.
func decodeIdentifier(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", err
		}
		return strings.TrimSpace(value), nil
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return "", err
	}
	return number.String(), nil
}

func decodeInt(raw []byte) (int, error) {
	var number int
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, err
	}
	return number, nil
}

func cloneRecord(record JudgeRecord) JudgeRecord {
	record.Judge.Subtasks = cloneSubtasks(record.Judge.Subtasks)
	return record
}

func cloneSubtasks(subtasks []any) []any {
	if subtasks == nil {
		return nil
	}
	cloned := make([]any, len(subtasks))
	for index, value := range subtasks {
		cloned[index] = cloneValue(value)
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = cloneValue(item)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneValue(item)
		}
		return cloned
	default:
		return value
	}
}

func jitterDuration(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}
	half := delay / 2
	if half <= 0 {
		return delay
	}
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

func nextDelay(current, maximum time.Duration) time.Duration {
	next := current * 2
	if next <= 0 || next > maximum {
		return maximum
	}
	return next
}

func (o *JudgeObserver) initialDelay() time.Duration {
	if o.policy.InitialPollDelay > 0 {
		return o.policy.InitialPollDelay
	}
	return 10 * time.Millisecond
}

func (o *JudgeObserver) maxDelay(initial time.Duration) time.Duration {
	maximum := o.policy.MaxPollDelay
	if maximum <= 0 {
		maximum = initial * 8
		if maximum > time.Second || maximum <= 0 {
			maximum = time.Second
		}
	}
	if maximum < initial {
		maximum = initial
	}
	return maximum
}

func fatalObservationError(err error) bool {
	return errors.Is(err, domain.ErrUnauthenticated) ||
		errors.Is(err, domain.ErrMalformedUpstream)
}

func reducedRecord(reducer *RecordReducer, rid string) JudgeRecord {
	record := reducer.Snapshot()
	if record.RID == "" {
		record.RID = rid
	}
	return record
}

func completionResult(
	parent context.Context,
	reducer *RecordReducer,
	rid string,
) (JudgeRecord, error) {
	record := reducedRecord(reducer, rid)
	if err := parent.Err(); err != nil {
		return record, fmt.Errorf("observe judge record: %w", err)
	}
	return record, domain.Wrap(domain.ErrJudgeTimeout, "observe judge record", nil)
}
