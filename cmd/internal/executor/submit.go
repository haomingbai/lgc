package executor

import (
	"context"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

// Verified fallback routes used when the runtime snapshot omits a template.
const (
	defaultSubmitRoute            = "/fe/api/problem/submit/{pid}"
	defaultSubmissionCaptchaRoute = "/api/verify/captcha"
	defaultRecordRoute            = "/record/{id}"
)

func routeOr(snapshot config.RuntimeSnapshot, name, fallback string) string {
	if value, ok := snapshot.Route(name); ok {
		return value
	}
	return fallback
}

func maxPollDelay(initial time.Duration) time.Duration {
	maximum := initial * 8
	if maximum < initial || maximum <= 0 {
		return initial
	}
	return maximum
}

func (e *Executor) submit(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	plan := bundle.Submit
	if plan == nil || plan.Session == nil {
		return nil, internalError("submit resources are incomplete")
	}

	builder, subExecutor, observer, err := prepareSubmitCollaborators(ctx, plan)
	if err != nil {
		return nil, err
	}

	built, err := builder.Build(submission.SubmissionInput{
		Problem:           domain.Problem{ID: plan.ProblemID},
		RequestedLanguage: plan.Language,
		SourcePath:        plan.SourcePath,
		Code:              plan.SourceText,
		RequestO2:         plan.RequestO2,
	})
	if err != nil {
		return nil, err
	}

	e.progress("submitting %s", plan.ProblemID)
	receipt, executeErr := subExecutor.Execute(ctx, plan.Session, built)
	if executeErr != nil {
		// Cookies may rotate during the exchange even when it fails.
		e.saveSession(ctx, bundle.Profile, plan.Session, plan.SessionStore)
		return nil, executeErr
	}

	data := submitData{
		ProblemID:      plan.ProblemID,
		RID:            receipt.RID,
		SubmitAccepted: true,
		LanguageID:     int(built.LanguageID),
		O2Requested:    plan.RequestO2,
	}
	if !plan.Wait || observer == nil {
		data.Waiting = observer != nil
		e.saveSession(ctx, bundle.Profile, plan.Session, plan.SessionStore)
		return data, nil
	}

	e.progress("waiting for judge result")
	record, observeErr := observer.Observe(ctx, receipt.RID)
	applyRecord(&data, record)
	e.saveSession(ctx, bundle.Profile, plan.Session, plan.SessionStore)
	if observeErr != nil {
		// A judge timeout is a partial success: the RID is still reported.
		return data, observeErr
	}
	return data, nil
}

func prepareSubmitCollaborators(
	ctx context.Context,
	plan *resources.SubmitPlan,
) (*submission.SubmissionBuilder, *submission.SubmissionExecutor, *judge.JudgeObserver, error) {
	if plan.SubmissionBuilder != nil && plan.SubmissionExecutor != nil {
		return plan.SubmissionBuilder, plan.SubmissionExecutor, plan.JudgeObserver, nil
	}
	if plan.Catalog == nil || plan.CatalogLoader == nil {
		return nil, nil, nil, internalError("submit resources are incomplete")
	}

	runtimeSnapshot, err := plan.CatalogLoader.Refresh(ctx, plan.Session)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := plan.Catalog.Replace(runtimeSnapshot); err != nil {
		return nil, nil, nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			"publish runtime catalog",
			err,
		)
	}

	current := plan.Catalog.Current()
	builder := plan.SubmissionBuilder
	if builder == nil {
		builder = submission.NewSubmissionBuilder(plan.Catalog)
	}
	subExecutor := plan.SubmissionExecutor
	if subExecutor == nil {
		subExecutor = submission.NewSubmissionExecutor(
			submission.NewSubmissionEncoder(),
			plan.CaptchaSolver,
			submission.SubmissionRoutes{
				Submit:            routeOr(current, "api.problem.submit", defaultSubmitRoute),
				SubmissionCaptcha: routeOr(current, "api.verify.captcha", defaultSubmissionCaptchaRoute),
			},
		)
		subExecutor.MaxCaptchaRetries = plan.CaptchaRetries
	}
	observer := plan.JudgeObserver
	if observer == nil {
		observer = judge.NewJudgeObserver(
			plan.Session,
			plan.Catalog,
			routeOr(current, "record.show", defaultRecordRoute),
			plan.RecordUpdateSource,
			judge.ObservationPolicy{
				InitialPollDelay: plan.PollInterval,
				MaxPollDelay:     maxPollDelay(plan.PollInterval),
				PollTimeout:      plan.JudgeTimeout,
			},
		)
	}
	return builder, subExecutor, observer, nil
}

func (e *Executor) saveSession(
	ctx context.Context,
	profile string,
	luoguSession *session.LuoguSession,
	store port.SessionStore,
) {
	if luoguSession == nil || store == nil {
		return
	}
	envelope, err := session.EncodeSessionSnapshot(luoguSession.Snapshot())
	if err != nil {
		e.warning("could not encode the session snapshot: %v", err)
		return
	}
	if err := store.Save(ctx, profile, envelope); err != nil {
		e.warning("could not save the session snapshot: %v", err)
	}
}
