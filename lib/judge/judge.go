// Package judge owns judge-record acquisition, reduction, and observation.
package judge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// Session is the narrow session capability required to observe judge records.
type Session interface {
	port.AuthorizedRequester
	EnsureCSRF(ctx context.Context) (string, error)
	ClearCSRF()
	BaseURL() string
}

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
	session      Session
	catalog      *config.Catalog
	recordRoute  string
	updateSource port.RecordUpdateSource
	policy       ObservationPolicy
}

// NewJudgeObserver creates an observer from one runtime route snapshot.
func NewJudgeObserver(
	sess Session,
	catalog *config.Catalog,
	recordRoute string,
	updateSource port.RecordUpdateSource,
	policy ObservationPolicy,
) *JudgeObserver {
	return &JudgeObserver{
		session:      sess,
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
	rid, route, err := o.prepareObserve(rid)
	if err != nil {
		return JudgeRecord{}, err
	}
	parent, observeCtx, cancel := o.observationContext(ctx)
	defer cancel()

	reducer := NewRecordReducer()
	state := &observationState{
		parent:     parent,
		observeCtx: observeCtx,
		route:      route,
		rid:        rid,
		reducer:    reducer,
	}
	if record, done, err := o.handleRefresh(state); done {
		return record, err
	}
	return o.pollLoop(state)
}

type observationState struct {
	parent         context.Context
	observeCtx     context.Context
	route          string
	rid            string
	reducer        *RecordReducer
	updates        <-chan domain.RecordUpdate
	updatesStarted bool
}

func (o *JudgeObserver) prepareObserve(rid string) (string, string, error) {
	if o == nil || isNilSession(o.session) {
		return "", "", domain.Wrap(
			domain.ErrUnauthenticated, "observe judge record", errMissingSession,
		)
	}
	if o.catalog == nil {
		return "", "", domain.Wrap(
			domain.ErrMalformedUpstream, "observe judge record", errMissingCatalog,
		)
	}
	rid = strings.TrimSpace(rid)
	if rid == "" {
		return "", "", domain.Wrap(
			domain.ErrMalformedUpstream, "observe judge record", errMissingRID,
		)
	}
	route, err := expandRecordRoute(o.recordRoute, rid)
	if err != nil {
		return "", "", err
	}
	return rid, route, nil
}

func (o *JudgeObserver) observationContext(
	ctx context.Context,
) (context.Context, context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if o.policy.PollTimeout > 0 {
		observeCtx, cancel := context.WithTimeout(ctx, o.policy.PollTimeout)
		return ctx, observeCtx, cancel
	}
	observeCtx, cancel := context.WithCancel(ctx)
	return ctx, observeCtx, cancel
}

func (o *JudgeObserver) startUpdates(state *observationState) {
	if state.updatesStarted || o.updateSource == nil {
		return
	}
	state.updatesStarted = true
	channel, err := o.updateSource.Follow(state.observeCtx, state.rid)
	if err != nil {
		// An unavailable advisory source never stops canonical polling.
		return
	}
	state.updates = channel
}

func (o *JudgeObserver) handleRefresh(
	state *observationState,
) (JudgeRecord, bool, error) {
	terminal, err := o.refresh(state.observeCtx, state.route, state.rid, state.reducer)
	if err != nil {
		if fatalObservationError(err) {
			return reducedRecord(state.reducer, state.rid), true, err
		}
		if state.observeCtx.Err() != nil {
			record, doneErr := completionResult(state.parent, state.reducer, state.rid)
			return record, true, doneErr
		}
		return JudgeRecord{}, false, nil
	}
	if terminal {
		return reducedRecord(state.reducer, state.rid), true, nil
	}
	o.startUpdates(state)
	return JudgeRecord{}, false, nil
}

func (o *JudgeObserver) pollLoop(state *observationState) (JudgeRecord, error) {
	delay := o.initialDelay()
	maximum := o.maxDelay(delay)
	timer := time.NewTimer(jitterDuration(delay))
	defer timer.Stop()

	for {
		select {
		case <-state.observeCtx.Done():
			return completionResult(state.parent, state.reducer, state.rid)
		case update, ok := <-state.updates:
			if !ok {
				// A closed channel ends the advisory subscription; polling
				// continues and a later canonical read restores the truth.
				state.updates = nil
				continue
			}
			_ = state.reducer.ApplyUpdate(update)
		case <-timer.C:
			if record, done, err := o.handleRefresh(state); done {
				return record, err
			}
			delay = nextDelay(delay, maximum)
			timer.Reset(jitterDuration(delay))
		}
	}
}

func isNilSession(sess Session) bool {
	if sess == nil {
		return true
	}
	value := reflect.ValueOf(sess)
	return value.Kind() == reflect.Pointer && value.IsNil()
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
		header := recordRequestHeaders(o.session.BaseURL(), csrf)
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

func recordRequestHeaders(baseURL, csrf string) http.Header {
	header := make(http.Header)
	header.Set("Accept", "application/json, text/plain, */*")
	header.Set("X-Requested-With", "XMLHttpRequest")
	header.Set("X-Lentille-Request", "content-only")
	if referer := siteReferer(baseURL); referer != "" {
		header.Set("Referer", referer)
	}
	if csrf != "" {
		header.Set("X-CSRF-Token", csrf)
	}
	return header
}
