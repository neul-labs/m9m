package auth

import "strings"

// Scope names for m9m (contracts/identity.md: m9m:read m9m:write).
const (
	ScopeRead  = "m9m:read"
	ScopeWrite = "m9m:write"
	// ScopeAdmin must be requested explicitly; the issuer grants it only to
	// org admins. It implies write and read.
	ScopeAdmin = "m9m:admin"
)

// ScopeAccess is what a token's scp allows, before the role is applied.
type ScopeAccess struct {
	// Restricted is false when the token carries no scp at all (local
	// session tokens, API keys, nk_ keys): the role alone decides.
	Restricted bool
	Read       bool
	Write      bool
	Admin      bool
}

// ParseScope reads a space-separated scp/scope claim. Products enforce both
// role and scp (decision #2): the role decides, scp can only narrow it.
// m9m:write implies read. An unrelated scope list (only offline_access, or
// another product's scopes) grants nothing.
func ParseScope(scp string) ScopeAccess {
	fields := strings.Fields(scp)
	if len(fields) == 0 {
		return ScopeAccess{}
	}
	a := ScopeAccess{Restricted: true}
	for _, s := range fields {
		switch s {
		case ScopeRead:
			a.Read = true
		case ScopeWrite:
			a.Read, a.Write = true, true
		case ScopeAdmin:
			a.Read, a.Write, a.Admin = true, true, true
		}
	}
	return a
}

// EffectiveRole narrows role by scp: without m9m:write an admin or member
// acts as a viewer, and without m9m:admin (which must be requested
// explicitly) an admin acts as a member. ok is false when scp grants no m9m
// access at all.
func EffectiveRole(role UserRole, scp string) (effective UserRole, ok bool) {
	a := ParseScope(scp)
	if !a.Restricted {
		return role, true
	}
	if !a.Read {
		return role, false
	}
	if !a.Write {
		return RoleViewer, true
	}
	if role == RoleAdmin && !a.Admin {
		return RoleMember, true
	}
	return role, true
}
