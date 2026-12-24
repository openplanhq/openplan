package api

import (
	"time"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/domain"
)

// meResponse is the identity envelope returned by GET /v1/me.
type meResponse struct {
	Sub                string             `json:"sub"`
	DisplayName        string             `json:"display_name"`
	Email              string             `json:"email,omitempty"`
	GlobalCapabilities globalCapabilities `json:"global_capabilities"`
	TenantID           string             `json:"tenant_id"`
	// OpenplanVersion is this api's own build (internal/version). The executor
	// and the web server run another only in the middle of an upgrade.
	OpenplanVersion string `json:"openplan_version"`
	// SessionExpiresAt is when this session ends: the earlier of its idle and
	// absolute bounds, both of which openplan owns. It lets the web client
	// re-authenticate at a quiet moment instead of being interrupted by a 401.
	// It is not a control: the API rejects an expired session regardless of
	// what the browser believes.
	SessionExpiresAt string `json:"session_expires_at,omitempty"`
}

// globalCapabilities encodes coarse-grained permissions answered by OpenFGA.
// The JSON names predate the move off IdP role claims and are kept: they
// are the web client's contract, and only the source of the answers changed.
//
// Only actions that need no resource belong here, one per platform-level
// feature, so the set grows with features and never with data. Anything asked
// of a stack or template rides on that resource's response instead, as
// stackCapabilitiesResponse does. Fields name actions, not roles: the client
// gates on what the caller may do, never on who they are.
type globalCapabilities struct {
	CanCreateStack bool `json:"can_create_stack"`
	// CanManageTemplates gates registering, syncing and deleting a template, so
	// the screens hide those buttons rather than leave them to earn a 403.
	CanManageTemplates bool `json:"can_manage_templates"`
	// CanReadTemplates gates the Templates nav item and /templates. A role on
	// any stack gives it, not only a platform role.
	CanReadTemplates bool `json:"can_read_templates"`
	// CanManagePlatformAccess gates the Access nav item and /access, where
	// platform roles are granted.
	CanManagePlatformAccess bool `json:"can_manage_platform_access"`
}

// meFromPrincipal maps the authenticated principal and its resolved platform
// capabilities to a meResponse. The capabilities are passed in rather than
// derived here, because answering them is an OpenFGA call the app layer owns.
func meFromPrincipal(principal authentication.Principal, tenantID domain.TenantID, capabilities globalCapabilities, version string) meResponse {
	sessionExpiresAt := ""
	if !principal.ExpiresAt.IsZero() {
		sessionExpiresAt = principal.ExpiresAt.UTC().Format(time.RFC3339)
	}

	return meResponse{
		Sub:                principal.Subject,
		DisplayName:        principal.DisplayName(),
		Email:              principal.Email,
		GlobalCapabilities: capabilities,
		TenantID:           string(tenantID),
		OpenplanVersion:    version,
		SessionExpiresAt:   sessionExpiresAt,
	}
}
