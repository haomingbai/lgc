package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

func (e *Executor) run(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	switch bundle.Command {
	case resources.CommandLogin:
		return e.login(ctx, bundle)
	case resources.CommandLogout:
		return e.logout(ctx, bundle)
	case resources.CommandSubmit:
		return e.submit(ctx, bundle)
	case resources.CommandProblem:
		return e.problem(ctx, bundle)
	case resources.CommandConfigShow:
		return e.configShow(bundle)
	case resources.CommandConfigPath:
		return e.configPath(bundle)
	case resources.CommandHelp:
		return e.help(bundle)
	case resources.CommandVersion:
		return e.version(), nil
	default:
		return nil, internalError("unsupported command %q", bundle.Command)
	}
}

func (e *Executor) login(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	plan := bundle.Login
	if plan == nil {
		return nil, internalError("login resources are incomplete")
	}
	account := strings.TrimSpace(plan.Account)
	if account == "" {
		return nil, usageError(
			"login requires an account: pass --account or set account in the configuration",
		)
	}
	if plan.Session == nil || plan.SessionStore == nil {
		return nil, internalError("login resources are incomplete")
	}

	password, err := e.readPassword(plan)
	if err != nil {
		return nil, err
	}
	e.progress("logging in as %s", account)

	credentials := session.Credentials{Account: account, Password: password}
	err = plan.Session.Login(ctx, credentials)
	credentials.Password = ""
	password = ""
	if err != nil {
		return nil, err
	}

	envelope, err := session.EncodeSessionSnapshot(plan.Session.Snapshot())
	if err != nil {
		return nil, internalError("encode session snapshot: %v", err)
	}
	if err := plan.SessionStore.Save(ctx, bundle.Profile, envelope); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, "save session snapshot", err)
	}

	data := loginData{Account: account, Profile: bundle.Profile}
	if user, ok := plan.Session.User(); ok {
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
	if bundle.Logout == nil || bundle.Logout.SessionStore == nil {
		return nil, internalError("logout resources are incomplete")
	}
	if err := bundle.Logout.SessionStore.Delete(ctx, bundle.Profile); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, "delete session snapshot", err)
	}
	return logoutData{Profile: bundle.Profile, Deleted: true}, nil
}

func (e *Executor) problem(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (any, error) {
	plan := bundle.Problem
	if plan == nil || plan.Loader == nil {
		return nil, internalError("problem resources are incomplete")
	}
	e.progress("fetching problem %s", plan.ProblemID)
	loaded, err := plan.Loader.Load(ctx, plan.ProblemID)
	if err != nil {
		return nil, err
	}
	return problemDataFrom(loaded), nil
}

func (e *Executor) configShow(
	bundle *resources.ExecutionResources,
) (any, error) {
	if bundle.ConfigShow == nil || len(bytes.TrimSpace(bundle.ConfigShow.Content)) == 0 {
		return nil, internalError("config show resources are incomplete")
	}
	return json.RawMessage(bytes.TrimSpace(bundle.ConfigShow.Content)), nil
}

func (e *Executor) configPath(
	bundle *resources.ExecutionResources,
) (any, error) {
	if bundle.ConfigPath == nil || bundle.ConfigPath.Path == "" {
		return nil, internalError("config path resources are incomplete")
	}
	return configPathData{Path: bundle.ConfigPath.Path}, nil
}

func (e *Executor) help(bundle *resources.ExecutionResources) (any, error) {
	if bundle.Help == nil {
		return nil, internalError("help resources are incomplete")
	}
	return helpData{
		Topic: bundle.Help.Topic,
		Text:  bundle.Help.Text,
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
