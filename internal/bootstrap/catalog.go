// Package bootstrap holds what the api reconciles in the permission store at
// each start, before it serves.
package bootstrap

import (
	"context"
	"fmt"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// SeedCatalog puts the tenant's template catalog inside the platform, and each
// of stacks in the catalog, so whoever holds a role on one can read the
// templates. CreateStack does the second for a new stack; this is for the
// stacks an install had before there was a catalog, and for one an older
// replica makes while an upgrade is still rolling out.
//
// It runs before serving, only adds, and stops the boot when it fails: without
// it people would be refused the templates and nothing would say why. stacks
// are the ones that exist: a deleted one's members hold no role, so its place
// would let nobody in, but every check would read it.
func SeedCatalog(ctx context.Context, auth *authorization.Authorization, tenantID domain.TenantID, stacks []domain.Stack) error {
	catalog, err := authorization.CatalogOf(string(tenantID))
	if err != nil {
		return fmt.Errorf("seed catalog: %w", err)
	}
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, catalog, authorization.RelationParent)
	if err != nil {
		return fmt.Errorf("seed catalog: build parent edge: %w", err)
	}
	grants := []authorization.Grant{parent}
	for _, stack := range stacks {
		object, err := authorization.ObjectFromID(authorization.TypeStack, string(stack.ID))
		if err != nil {
			return fmt.Errorf("seed catalog: stack %q: %w", stack.ID, err)
		}
		grant, err := authorization.NewCatalogGrant(object, catalog)
		if err != nil {
			return fmt.Errorf("seed catalog: stack %q: %w", stack.ID, err)
		}
		grants = append(grants, grant)
	}
	if err := auth.Ensure(ctx, grants...); err != nil {
		return fmt.Errorf("seed catalog: %w", err)
	}
	return nil
}
