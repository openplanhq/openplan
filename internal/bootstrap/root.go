// Package bootstrap holds the reconciliation a fresh install needs before it
// can be administered at all.
package bootstrap

import (
	"context"
	"errors"
	"fmt"

	"github.com/vishu42/openplan/internal/authorization"
)

// SeedRoot makes a fresh install administrable: it writes the
// {user:<sub>, root, platform:openplan} tuple for each identity-provider sub
// configured as root, in order. Several let an install start with, say, an
// SSO root and a break-glass password root.
//
// Root is not a bypass and not a special code path. It is an identity-provider
// user plus an ordinary tuple, so every authorization question about it is
// still answered by OpenFGA. openplan holds no credential for it: whoever the
// provider signs in with that sub is root. What makes it root is the
// relation, and `root` sits outside the grantable set
// (internal/authorization/relations.go), so the grant API cannot revoke it —
// stated honestly rather than offered as a delete the next boot would
// silently undo.
//
// Add-only. A changed subject adds a root and leaves the previous one in
// place: removing a root is a deliberate act, not a side effect of a restart.
//
// Every failure stops the boot, at the first subject that fails. Running with
// fewer administrators than configured is the worse outcome, and it is silent:
// every route answers 403 to the missing one and nothing says why.
func SeedRoot(ctx context.Context, auth *authorization.Authorization, subjects ...string) error {
	for _, subject := range subjects {
		if err := seedRoot(ctx, auth, subject); err != nil {
			return err
		}
	}
	return nil
}

func seedRoot(ctx context.Context, auth *authorization.Authorization, subject string) error {
	rootSubject, err := authorization.SubjectFromOIDCSub(subject)
	if err != nil {
		return fmt.Errorf("seed root: %w", err)
	}

	// Checked before written so the reconcile is genuinely add-only rather
	// than a write that happens to be idempotent — and so a boot against a
	// store that already has it does no write at all.
	//
	// Seeding runs at startup, outside any unit of work, so this takes the
	// datastore's non-transactional path. That path exists for exactly this.
	isRoot := func() (bool, error) {
		return auth.Can(ctx, rootSubject.ID(), authorization.RelationRoot, authorization.Platform)
	}
	held, err := isRoot()
	if err != nil {
		return fmt.Errorf("seed root: check root relationship: %w", err)
	}
	if held {
		return nil
	}

	// NewStructuralRelationship rather than NewGrant: `root` is not
	// grantable, and that refusal is the only thing standing between the
	// grant API and this tuple, so seeding goes through the separate door
	// instead of the refusal being relaxed.
	relationship, err := authorization.NewStructuralRelationship(rootSubject, authorization.Platform, authorization.RelationRoot)
	if err != nil {
		return fmt.Errorf("seed root: build root relationship: %w", err)
	}
	if err := auth.Grant(ctx, relationship); err != nil {
		// api replicas starting together can each find no root and each
		// write it, and OpenFGA refuses all but the first write. Root being
		// there is what seeding is for, whoever wrote it, so a refused write
		// stops the boot unless a second look finds root there.
		held, checkErr := isRoot()
		if checkErr == nil && held {
			return nil
		}
		return fmt.Errorf("seed root: write root relationship: %w", errors.Join(err, checkErr))
	}
	return nil
}
