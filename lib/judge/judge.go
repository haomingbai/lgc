// Package judge owns judge-record acquisition, reduction, and observation.
package judge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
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
