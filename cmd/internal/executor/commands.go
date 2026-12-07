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
	case resources.CommandConfigInit:
		return e.configInit(bundle)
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

func (e *Executor) configInit(
	bundle *resources.ExecutionResources,
) (any, error) {
	plan := bundle.ConfigInit
	if plan == nil || plan.Path == "" {
		return nil, internalError("config init resources are incomplete")
	}
	if info, err := os.Stat(plan.Path); err == nil && info.IsDir() {
		return nil, usageError("configuration path is a directory: %s", plan.Path)
	}
	if err := os.MkdirAll(filepath.Dir(plan.Path), 0o700); err != nil {
		return nil, domain.Wrap(domain.ErrUsage, "create configuration directory", err)
	}

	var err error
	if plan.Force {
		err = writeConfigAtomic(plan.Path, plan.Content)
	} else {
		err = writeConfigExclusive(plan.Path, plan.Content)
	}
	if err != nil {
		return nil, err
	}
	return configInitData{Path: plan.Path, Created: true}, nil
}

func writeConfigExclusive(path string, content []byte) error {
	fileHandle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return usageError(
				"configuration file already exists: %s (use --force to overwrite)",
				path,
			)
		}
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if _, err := fileHandle.Write(content); err != nil {
		_ = fileHandle.Close()
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if err := fileHandle.Close(); err != nil {
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	return nil
}

func writeConfigAtomic(path string, content []byte) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".config.tmp-*")
	if err != nil {
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(temporaryPath)
		}
	}()

	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if err := temporary.Close(); err != nil {
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return domain.Wrap(domain.ErrUsage, "write configuration", err)
	}
	committed = true
	return nil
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
