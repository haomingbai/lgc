package judge

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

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
