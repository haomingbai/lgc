package resources

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
)

func (g *Generator) generateLogin(
	ctx context.Context,
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	solver, err := g.openConfiguredCaptcha(ctx, cfg, bundle)
	if err != nil {
		return err
	}

	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return err
	}
	bundle.track(store)

	retries := cfg.CaptchaRetries
	luoguSession, err := session.NewSession(session.SessionOptions{
		BaseURL:        cfg.BaseURL,
		RequestTimeout: cfg.RequestTimeout,
		CaptchaSolver:  solver,
		CaptchaRetries: &retries,
	})
	if err != nil {
		return err
	}
	bundle.track(luoguSession)

	account := cfg.Account
	if invocation.AccountSet {
		account = invocation.Account
	}
	bundle.Login = &LoginPlan{
		Account:        account,
		PasswordEnv:    invocation.PasswordEnv,
		PasswordEnvSet: invocation.PasswordEnvSet,
		PasswordStdin:  invocation.PasswordStdinSet && invocation.PasswordStdin,
		Session:        luoguSession,
		SessionStore:   store,
	}
	return nil
}

func (g *Generator) generateLogout(
	ctx context.Context,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return err
	}
	bundle.track(store)
	bundle.Logout = &LogoutPlan{SessionStore: store}
	return nil
}

func (g *Generator) generateSubmit(
	ctx context.Context,
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	store, snapshot, err := g.loadSubmitSession(ctx, cfg, bundle)
	if err != nil {
		return err
	}
	sourceText, err := g.readSource(invocation)
	if err != nil {
		return err
	}
	language := resolveSubmitLanguage(invocation, cfg)
	if strings.TrimSpace(language) == "" &&
		(!invocation.SourcePathSet || strings.TrimPrefix(filepath.Ext(strings.TrimSpace(invocation.SourcePath)), ".") == "") {
		return domain.Wrap(
			domain.ErrUsage,
			"submit",
			errors.New("submit requires a language: pass --lang, set language in the configuration, or use --source with a recognized file extension"),
		)
	}
	solver, err := g.openOptionalCaptcha(ctx, cfg, bundle)
	if err != nil {
		return err
	}
	luoguSession, err := session.RestoreSession(session.SessionOptions{
		BaseURL:        cfg.BaseURL,
		RequestTimeout: cfg.RequestTimeout,
		CaptchaSolver:  solver,
	}, snapshot)
	if err != nil {
		return domain.Wrap(domain.ErrUnauthenticated, "restore session", err)
	}
	bundle.track(luoguSession)

	catalog, err := config.NewCatalog(config.DefaultSnapshot())
	if err != nil {
		return domain.Wrap(domain.ErrMalformedUpstream, "create runtime catalog", err)
	}
	updateSource, err := g.openOptionalRecordUpdate(ctx, cfg, luoguSession, bundle)
	if err != nil {
		return err
	}

	bundle.Submit = buildSubmitPlan(
		invocation,
		cfg,
		sourceText,
		luoguSession,
		store,
		catalog,
		solver,
		updateSource,
	)
	return nil
}

func resolveSubmitLanguage(
	invocation arguments.Invocation,
	cfg configuration.Configuration,
) string {
	if invocation.LanguageSet {
		return invocation.Language
	}
	return cfg.DefaultLanguage
}

func buildSubmitPlan(
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	sourceText string,
	luoguSession *session.LuoguSession,
	store port.SessionStore,
	catalog *config.Catalog,
	solver port.CaptchaSolver,
	updateSource port.RecordUpdateSource,
) *SubmitPlan {
	language := resolveSubmitLanguage(invocation, cfg)
	sourcePath := ""
	if invocation.SourcePathSet {
		sourcePath = invocation.SourcePath
	}
	wait := true
	if invocation.WaitSet {
		wait = invocation.Wait
	}
	return &SubmitPlan{
		ProblemID:          invocation.ProblemID,
		Language:           language,
		SourcePath:         sourcePath,
		SourceText:         sourceText,
		RequestO2:          invocation.RequestO2,
		Wait:               wait,
		CaptchaRetries:     cfg.CaptchaRetries,
		PollInterval:       cfg.PollInterval,
		JudgeTimeout:       cfg.JudgeTimeout,
		Session:            luoguSession,
		SessionStore:       store,
		Catalog:            catalog,
		CatalogLoader:      config.NewHTTPLoader(),
		CaptchaSolver:      solver,
		RecordUpdateSource: updateSource,
	}
}

func (g *Generator) loadSubmitSession(
	ctx context.Context,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) (port.SessionStore, session.SessionSnapshot, error) {
	store, err := g.openSessionStore(ctx, cfg)
	if err != nil {
		return nil, session.SessionSnapshot{}, err
	}
	bundle.track(store)

	envelope, found, err := store.Load(ctx, cfg.Profile)
	if err != nil {
		return nil, session.SessionSnapshot{}, domain.Wrap(
			domain.ErrPlugin,
			"load session snapshot",
			err,
		)
	}
	if !found {
		return nil, session.SessionSnapshot{}, domain.Wrap(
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
		return nil, session.SessionSnapshot{}, domain.Wrap(
			domain.ErrUnauthenticated,
			"decode session snapshot",
			err,
		)
	}
	return store, snapshot, nil
}

func (g *Generator) openOptionalCaptcha(
	ctx context.Context,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) (port.CaptchaSolver, error) {
	if cfg.CaptchaStrategy != configuration.CaptchaStrategyRoundRobin && cfg.Plugins.Captcha == "" {
		return nil, nil
	}
	return g.openConfiguredCaptcha(ctx, cfg, bundle)
}

func (g *Generator) openOptionalRecordUpdate(
	ctx context.Context,
	cfg configuration.Configuration,
	luoguSession *session.LuoguSession,
	bundle *ExecutionResources,
) (port.RecordUpdateSource, error) {
	if cfg.Plugins.RecordUpdate == "" {
		return nil, nil
	}
	factory, ok := g.registry.recordUpdateFactory(cfg.Plugins.RecordUpdate)
	if !ok {
		// An optional update provider that is not bundled falls back to the
		// required HTTP polling path.
		return nil, nil
	}
	source, err := factory(
		ctx,
		luoguSession,
		cloneProviderConfig(cfg.PluginConfig[cfg.Plugins.RecordUpdate]),
	)
	if err != nil {
		return nil, pluginError(
			"open record update source "+cfg.Plugins.RecordUpdate,
			err,
		)
	}
	if source != nil {
		bundle.track(source)
	}
	return source, nil
}

func (g *Generator) generateProblem(
	ctx context.Context,
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	luoguSession, err := g.openOptionalSession(ctx, cfg, bundle)
	if err != nil {
		return err
	}
	bundle.track(luoguSession)

	loader, err := g.openProblemLoader(ctx, cfg, luoguSession)
	if err != nil {
		return err
	}
	bundle.track(loader)
	bundle.Problem = &ProblemPlan{
		ProblemID: invocation.ProblemID,
		Loader:    loader,
	}
	return nil
}

func (g *Generator) generateConfigInit(
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	path, err := resolveConfigPath(cfg.Path)
	if err != nil {
		return err
	}
	content, err := configuration.Encode(configuration.DefaultFile(g.registry))
	if err != nil {
		return err
	}
	bundle.ConfigInit = &ConfigInitPlan{
		Path:    path,
		Force:   invocation.ConfigForce,
		Content: content,
	}
	return nil
}

func generateConfigShow(
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	content, err := configuration.Encode(configuration.EffectiveFile(cfg))
	if err != nil {
		return err
	}
	bundle.ConfigShow = &ConfigShowPlan{Content: content}
	return nil
}

func generateConfigPath(
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	path, err := resolveConfigPath(cfg.Path)
	if err != nil {
		return err
	}
	bundle.ConfigPath = &ConfigPathPlan{Path: path}
	return nil
}

func resolveConfigPath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return configuration.DefaultPath()
}

// openOptionalSession restores a saved session when one exists. Anonymous
// access is allowed when the profile has no saved snapshot.
func (g *Generator) openOptionalSession(
	ctx context.Context,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) (*session.LuoguSession, error) {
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
