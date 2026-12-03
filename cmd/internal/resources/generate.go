package resources

import (
	"context"
	"fmt"
	"time"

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

func (g *Generator) generateLogin(
	ctx context.Context,
	bundle *ExecutionResources,
) error {
	cfg := bundle.Configuration

	solver, err := g.openCaptcha(ctx, cfg, cfg.Plugins.Captcha)
	if err != nil {
		return err
	}
	bundle.Captcha = solver
	bundle.track(solver)

	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return err
	}
	bundle.SessionStore = store
	bundle.track(store)

	luoguSession, err := session.NewSession(session.SessionOptions{
		BaseURL:        cfg.BaseURL,
		RequestTimeout: cfg.RequestTimeout,
		CaptchaSolver:  solver,
	})
	if err != nil {
		return err
	}
	bundle.LuoguSession = luoguSession
	bundle.track(luoguSession)
	return nil
}

func (g *Generator) generateLogout(
	ctx context.Context,
	bundle *ExecutionResources,
) error {
	store, err := g.openSessionStore(ctx, bundle.Configuration)
	if err != nil {
		return err
	}
	bundle.SessionStore = store
	bundle.track(store)
	return nil
}

func (g *Generator) generateSubmit(
	ctx context.Context,
	bundle *ExecutionResources,
) error {
	cfg := bundle.Configuration

	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return err
	}
	bundle.SessionStore = store
	bundle.track(store)

	envelope, found, err := store.Load(ctx, cfg.Profile)
	if err != nil {
		return domain.Wrap(domain.ErrPlugin, "load session snapshot", err)
	}
	if !found {
		return domain.Wrap(
			domain.ErrUnauthenticated,
			"load session snapshot",
			fmt.Errorf(
				"no saved session for profile %q; run %q first",
				cfg.Profile,
				"lgc login",
			),
		)
	}
	snapshot, err := session.DecodeSessionSnapshot(envelope)
	if err != nil {
		return domain.Wrap(domain.ErrUnauthenticated, "decode session snapshot", err)
	}

	sourceText, err := g.readSource(bundle.Invocation)
	if err != nil {
		return err
	}
	bundle.SourceText = sourceText

	var solver port.CaptchaSolver
	if cfg.Plugins.Captcha != "" {
		solver, err = g.openCaptcha(ctx, cfg, cfg.Plugins.Captcha)
		if err != nil {
			return err
		}
		bundle.Captcha = solver
		bundle.track(solver)
	}

	luoguSession, err := session.RestoreSession(session.SessionOptions{
		BaseURL:        cfg.BaseURL,
		RequestTimeout: cfg.RequestTimeout,
		CaptchaSolver:  solver,
	}, snapshot)
	if err != nil {
		return domain.Wrap(domain.ErrUnauthenticated, "restore session", err)
	}
	bundle.LuoguSession = luoguSession
	bundle.track(luoguSession)

	catalog, err := config.NewCatalog(config.DefaultSnapshot())
	if err != nil {
		return domain.Wrap(domain.ErrMalformedUpstream, "create runtime catalog", err)
	}
	runtimeSnapshot, err := config.NewHTTPLoader().Refresh(ctx, luoguSession)
	if err != nil {
		return err
	}
	if err := catalog.Replace(runtimeSnapshot); err != nil {
		return domain.Wrap(domain.ErrMalformedUpstream, "publish runtime catalog", err)
	}
	bundle.Catalog = catalog

	current := catalog.Current()
	submissionExecutor := submission.NewSubmissionExecutor(
		submission.NewSubmissionEncoder(),
		solver,
		submission.SubmissionRoutes{
			Submit:            routeOr(current, "api.problem.submit", defaultSubmitRoute),
			SubmissionCaptcha: routeOr(current, "api.verify.captcha", defaultSubmissionCaptchaRoute),
		},
	)
	submissionExecutor.MaxCaptchaRetries = cfg.CaptchaRetries
	bundle.SubmissionBuilder = submission.NewSubmissionBuilder(catalog)
	bundle.SubmissionExecutor = submissionExecutor

	var updateSource port.RecordUpdateSource
	if cfg.Plugins.RecordUpdate != "" {
		if factory, ok := g.registry.recordUpdateFactory(cfg.Plugins.RecordUpdate); ok {
			source, sourceErr := factory(
				ctx,
				luoguSession,
				cloneProviderConfig(cfg.PluginConfig[cfg.Plugins.RecordUpdate]),
			)
			if sourceErr != nil {
				return pluginError(
					"open record update source "+cfg.Plugins.RecordUpdate,
					sourceErr,
				)
			}
			if source != nil {
				updateSource = source
				bundle.RecordUpdateSource = source
				bundle.track(source)
			}
		}
		// An optional update provider that is not bundled falls back to the
		// required HTTP polling path.
	}

	bundle.JudgeObserver = judge.NewJudgeObserver(
		luoguSession,
		catalog,
		routeOr(current, "record.show", defaultRecordRoute),
		updateSource,
		judge.ObservationPolicy{
			InitialPollDelay: cfg.PollInterval,
			MaxPollDelay:     maxPollDelay(cfg.PollInterval),
			PollTimeout:      cfg.JudgeTimeout,
		},
	)
	return nil
}

func (g *Generator) generateProblem(
	ctx context.Context,
	bundle *ExecutionResources,
) error {
	luoguSession, err := g.openOptionalSession(ctx, bundle)
	if err != nil {
		return err
	}
	bundle.LuoguSession = luoguSession
	bundle.track(luoguSession)

	loader, err := g.openProblemLoader(ctx, bundle.Configuration, luoguSession)
	if err != nil {
		return err
	}
	bundle.ProblemLoader = loader
	bundle.track(loader)
	return nil
}

// openOptionalSession restores a saved session when one exists. Anonymous
// access is allowed when the profile has no saved snapshot.
func (g *Generator) openOptionalSession(
	ctx context.Context,
	bundle *ExecutionResources,
) (*session.LuoguSession, error) {
	cfg := bundle.Configuration
	options := session.SessionOptions{
		BaseURL:        cfg.BaseURL,
		RequestTimeout: cfg.RequestTimeout,
	}

	if cfg.Plugins.SessionStore == "" {
		return session.NewSession(options)
	}

	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return nil, err
	}
	bundle.SessionStore = store
	bundle.track(store)

	envelope, found, err := store.Load(ctx, cfg.Profile)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, "load session snapshot", err)
	}
	if !found {
		return session.NewSession(options)
	}
	snapshot, err := session.DecodeSessionSnapshot(envelope)
	if err != nil {
		return nil, domain.Wrap(domain.ErrUnauthenticated, "decode session snapshot", err)
	}
	restored, err := session.RestoreSession(options, snapshot)
	if err != nil {
		return nil, domain.Wrap(domain.ErrUnauthenticated, "restore session", err)
	}
	return restored, nil
}
