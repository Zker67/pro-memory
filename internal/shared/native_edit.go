package shared

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Zker67/pro-memory/internal/nativememory"
	"github.com/Zker67/pro-memory/internal/project"
	"github.com/Zker67/pro-memory/internal/store"
)

type (
	EditInput  = nativememory.EditInput
	EditResult = nativememory.EditResult
	EditBackup = nativememory.EditBackup
)

type BackupInput struct {
	Grant string `json:"grant"`
	Ref   string `json:"ref"`
}
type BackupPage struct {
	Items []EditBackup `json:"items"`
}

var errNativeWrite = errors.New("当前项目没有此原生记忆的写权限，或来源不支持安全写回")

func (s *Service) editFlags(g Grant, item *NativeItem) {
	if g.ProjectKey != "" && g.ProjectKey != s.current.Key {
		item.Reference = "(ref:" + g.ProjectKey + "/" + g.Agent + "/" + item.Ref + ")"
		return
	}
	test := g
	test.Writable = true
	item.CanEdit = nativememory.Editable(test, *item)
	item.Editable = g.Writable && item.CanEdit
}

// NativeAccess is a local management action, never an MCP tool. A broad
// read cannot toggle a grant belonging to a different workspace.
func (s *Service) NativeAccess(ctx context.Context, id string, writable bool) (Grant, error) {
	local := s.WithNativeScope("project")
	var g Grant
	var err error
	if writable {
		g, err = local.grant(ctx, id)
	} else {
		g, err = local.managedGrant(ctx, id)
	}
	if err != nil {
		return Grant{}, err
	}
	if writable {
		if _, err = local.config(); err != nil {
			return Grant{}, err
		}
		if err = local.verifyWriteProject(ctx, g); err != nil {
			return Grant{}, err
		}
		page, err := nativememory.Scan(ctx, g, "")
		if err != nil {
			return Grant{}, errSource
		}
		available := false
		for _, item := range page.Items {
			local.editFlags(g, &item)
			if item.CanEdit {
				available = true
				break
			}
		}
		if !available {
			return Grant{}, errNativeWrite
		}
	}
	st, err := local.writer()
	if err != nil {
		return Grant{}, err
	}
	defer st.Close()
	if writable {
		if err = local.pinSource(ctx, st, g.ID); err != nil {
			return Grant{}, err
		}
	}
	if err = st.SetNativeWrite(ctx, store.SharedGrant(g), writable); err != nil {
		return Grant{}, safeError(err)
	}
	g.Writable = writable
	// Only normal lookups need the internal write generation.
	g.WriteEpoch = ""
	return g, nil
}

func (s *Service) verifyWriteProject(ctx context.Context, g Grant) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if g.ProjectKey == "" {
		return nil
	}
	if g.ProjectKey != s.current.Key || project.Resolve(s.current.Root).Key != s.current.Key {
		return errNativeWrite
	}
	st, err := s.reader()
	if err != nil {
		return errNativeWrite
	}
	// A fresh workspace has no registry yet. Register it only after the
	// user commits a write, never during discovery or preview.
	if st == nil {
		if AutomaticSource(g.ID) {
			return nil
		}
		return errNativeWrite
	}
	defer st.Close()
	if _, err = st.GetProjectByKey(s.current.Key); errors.Is(err, sql.ErrNoRows) && AutomaticSource(g.ID) {
		return nil
	}
	return s.writable(st, false)
}

func (s *Service) editGrant(ctx context.Context, id string, local bool) (Grant, error) {
	g, err := s.WithNativeScope("project").grant(ctx, id)
	if err != nil {
		return Grant{}, err
	}
	if local {
		g.Writable = true
		g.WriteEpoch = "local:" + g.ID + ":" + g.WriteEpoch
	} else if !g.Writable || g.WriteEpoch == "" {
		return Grant{}, errNativeWrite
	}
	if err = s.verifyWriteProject(ctx, g); err != nil {
		return Grant{}, err
	}
	return g, nil
}

func (s *Service) NativeEdit(ctx context.Context, in EditInput) (EditResult, error) {
	return s.editNative(ctx, in, false)
}

// LocalNativeEdit is for a trusted desktop action only. No persistent
// client write access is created or required.
func (s *Service) LocalNativeEdit(ctx context.Context, in EditInput) (EditResult, error) {
	return s.editNative(ctx, in, true)
}

func (s *Service) editNative(ctx context.Context, in EditInput, local bool) (EditResult, error) {
	g, err := s.editGrant(ctx, in.Grant, local)
	if err != nil {
		return EditResult{}, err
	}
	return nativememory.Edit(ctx, s.home, g, in, func() error {
		current, err := s.editGrant(ctx, g.ID, local)
		if err != nil || current != g {
			return errNativeWrite
		}
		return nil
	}, func(apply func() error) error {
		st, err := s.writer()
		if err != nil {
			return err
		}
		defer st.Close()
		if local {
			if err = s.pinSource(ctx, st, g.ID); err != nil {
				return err
			}
			err = st.GuardLocalNativeEdit(ctx, store.SharedGrant(g), s.current, apply)
		} else {
			err = st.GuardNativeEdit(ctx, store.SharedGrant(g), s.current, apply)
		}
		if errors.Is(err, store.ErrSharedUnavailable) {
			return errNativeWrite
		}
		return err
	})
}

func (s *Service) NativeBackups(ctx context.Context, in BackupInput) (BackupPage, error) {
	return s.nativeBackups(ctx, in, false)
}

// LocalNativeBackups is for a trusted desktop action only. No persistent
// client write access is created or required.
func (s *Service) LocalNativeBackups(ctx context.Context, in BackupInput) (BackupPage, error) {
	return s.nativeBackups(ctx, in, true)
}

func (s *Service) nativeBackups(ctx context.Context, in BackupInput, local bool) (BackupPage, error) {
	g, err := s.editGrant(ctx, in.Grant, local)
	if err != nil {
		return BackupPage{}, err
	}
	rows, err := nativememory.EditBackups(ctx, s.home, g, in.Ref)
	if err != nil {
		return BackupPage{}, err
	}
	if current, err := s.editGrant(ctx, g.ID, local); err != nil || g != current {
		return BackupPage{}, errNativeWrite
	}
	return BackupPage{Items: append([]EditBackup{}, rows...)}, nil
}
