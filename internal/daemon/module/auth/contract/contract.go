// Package contract declares authentication, group, capability bitmasks, token, and identity UID contracts.
package contract

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gobwas/glob"

	"github.com/xy200303/runbox/internal/shared/caller"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	Master          = "master"
	Business        = "business"
	Admin           = "admin"
	DefaultGroup    = "default"
	DomainSystem    = "_system"
	DomainWildcard  = "*"
	Execute         = "execute"
	Read            = "files.read"
	Write           = "files.write"
	DeleteWorkspace = "workspace.delete"
	Metrics         = "metrics.read"
	GroupsRead      = "groups.read"
	GroupsWrite     = "groups.write"
	TokensRead      = "tokens.read"
	TokensWrite     = "tokens.write"
	AuditRead       = "audit.read"
	Monitor         = "monitor.read"
	Policies        = "policies.write"
	SettingsRead    = "settings.read"
	Settings        = "settings.write"
	StopTasks       = "tasks.stop"
	NodesRead       = "nodes.read"
	NodesWrite      = "nodes.write"
	JoinReveal      = "join.reveal"
	JoinConfigure   = "join.configure"
	JoinRotate      = "join.rotate"
)

// Domain objects and actions mapped to strongly-typed CapMask bitflags.
const (
	ObjSandbox    = "sandbox"
	ObjFiles      = "files"
	ObjWorkspaces = "workspaces"
	ObjConsole    = "console"
	ObjOverview   = "overview"
	ObjTasks      = "tasks"
	ObjPolicies   = "policies"
	ObjAudit      = "audit"
	ObjTokens     = "tokens"
	ObjGroups     = "groups"
	ObjSettings   = "settings"
	ObjNodes      = "nodes"
	ObjJoin       = "join"
	ObjMetrics    = "metrics"

	ActExecute   = "execute"
	ActRead      = "read"
	ActWrite     = "write"
	ActDelete    = "delete"
	ActStop      = "stop"
	ActManage    = "manage"
	ActAccess    = "access"
	ActReveal    = "reveal"
	ActConfigure = "configure"
	ActRotate    = "rotate"
)

// CapMask encodes compile-time verified capability bitflags (< 1 ns bitwise evaluation).
type CapMask uint64

const (
	CapSandboxExec CapMask = 1 << iota
	CapFilesRead
	CapFilesWrite
	CapWorkspacesDelete
	CapConsoleAccess
	CapOverviewRead
	CapTasksRead
	CapTasksStop
	CapPoliciesRead
	CapPoliciesWrite
	CapAuditRead
	CapGroupsRead
	CapTokensRead
	CapTokensWrite

	// System-wide (_system) capabilities.
	CapSystemMetricsRead
	CapSystemGroupsManage
	CapSystemSettingsRead
	CapSystemSettingsWrite
	CapSystemNodesRead
	CapSystemNodesWrite
	CapSystemJoinReveal
	CapSystemJoinConfigure
	CapSystemJoinRotate
)

const (
	MaskDataPlane   = CapSandboxExec | CapFilesRead | CapFilesWrite | CapWorkspacesDelete
	MaskGroupViewer = CapConsoleAccess | CapOverviewRead | CapTasksRead | CapPoliciesRead | CapAuditRead | CapGroupsRead
	MaskGroupAdmin  = MaskDataPlane | MaskGroupViewer | CapTasksStop | CapPoliciesWrite | CapTokensRead | CapTokensWrite
	MaskSystemAll   = CapSystemMetricsRead | CapSystemGroupsManage | CapSystemSettingsRead | CapSystemSettingsWrite |
		CapSystemNodesRead | CapSystemNodesWrite | CapSystemJoinReveal | CapSystemJoinConfigure | CapSystemJoinRotate
	MaskSuperadmin  = MaskGroupAdmin | MaskSystemAll
	MaskReadOnlyEnv = MaskGroupViewer | CapFilesRead | CapSystemMetricsRead
)

func (m CapMask) Has(required CapMask) bool {
	return (m & required) == required
}

// RoleCapMasks resolves the (systemMask, groupMask) bitflags for a token grant.
func RoleCapMasks(g Grant) (sysMask, grpMask CapMask) {
	if g.IsSuperadmin() {
		return MaskSystemAll, MaskGroupAdmin
	}
	switch g.Role {
	case sandbox.RoleGroupAdmin:
		return 0, MaskGroupAdmin
	case sandbox.RoleGroupRunner:
		return 0, MaskDataPlane
	case sandbox.RoleGroupViewer:
		var extraSys, extraGrp CapMask
		if slices.Contains(g.Permissions, Read) {
			extraGrp |= CapFilesRead
		}
		if slices.Contains(g.Permissions, Metrics) {
			extraSys |= CapSystemMetricsRead
		}
		return extraSys, MaskGroupViewer | extraGrp
	}
	if g.Purpose == Admin {
		grpMask |= CapConsoleAccess
	}
	for _, perm := range g.Permissions {
		sys, bit, ok := PermissionBit(perm)
		if !ok {
			continue
		}
		if sys {
			sysMask |= bit
		} else {
			grpMask |= bit
			if bit == CapOverviewRead {
				grpMask |= CapTasksRead | CapPoliciesRead
			}
		}
	}
	return sysMask, grpMask
}

// PermissionBit maps a string permission name to its compile-time CapMask bitflag.
func PermissionBit(perm string) (systemScoped bool, bit CapMask, ok bool) {
	switch perm {
	case Execute:
		return false, CapSandboxExec, true
	case Read:
		return false, CapFilesRead, true
	case Write:
		return false, CapFilesWrite, true
	case DeleteWorkspace:
		return false, CapWorkspacesDelete, true
	case Metrics:
		return true, CapSystemMetricsRead, true
	case GroupsRead:
		return false, CapGroupsRead, true
	case GroupsWrite:
		return true, CapSystemGroupsManage, true
	case TokensRead:
		return false, CapTokensRead, true
	case TokensWrite:
		return false, CapTokensWrite, true
	case AuditRead:
		return false, CapAuditRead, true
	case Monitor:
		return false, CapOverviewRead, true
	case Policies:
		return false, CapPoliciesWrite, true
	case StopTasks:
		return false, CapTasksStop, true
	case SettingsRead:
		return true, CapSystemSettingsRead, true
	case Settings:
		return true, CapSystemSettingsWrite, true
	case NodesRead:
		return true, CapSystemNodesRead, true
	case NodesWrite:
		return true, CapSystemNodesWrite, true
	case JoinReveal:
		return true, CapSystemJoinReveal, true
	case JoinConfigure:
		return true, CapSystemJoinConfigure, true
	case JoinRotate:
		return true, CapSystemJoinRotate, true
	default:
		return false, 0, false
	}
}

// ObjectActionBit maps an (obj, act) pair to its compile-time CapMask bitflag.
func ObjectActionBit(dom, obj, act string) (systemScoped bool, bit CapMask, ok bool) {
	switch obj {
	case ObjSandbox:
		if act == ActExecute {
			return false, CapSandboxExec, true
		}
	case ObjFiles:
		switch act {
		case ActRead:
			return false, CapFilesRead, true
		case ActWrite:
			return false, CapFilesWrite, true
		}
	case ObjWorkspaces:
		if act == ActDelete {
			return false, CapWorkspacesDelete, true
		}
	case ObjConsole:
		if act == ActAccess {
			return false, CapConsoleAccess, true
		}
	case ObjOverview:
		if act == ActRead {
			return false, CapOverviewRead, true
		}
	case ObjTasks:
		switch act {
		case ActRead:
			return false, CapTasksRead, true
		case ActStop:
			return false, CapTasksStop, true
		}
	case ObjPolicies:
		switch act {
		case ActRead:
			return false, CapPoliciesRead, true
		case ActWrite:
			return false, CapPoliciesWrite, true
		}
	case ObjAudit:
		if act == ActRead {
			return false, CapAuditRead, true
		}
	case ObjGroups:
		switch act {
		case ActRead:
			return false, CapGroupsRead, true
		case ActManage:
			return true, CapSystemGroupsManage, true
		}
	case ObjTokens:
		switch act {
		case ActRead:
			return false, CapTokensRead, true
		case ActWrite:
			return false, CapTokensWrite, true
		}
	case ObjMetrics:
		if act == ActRead {
			return true, CapSystemMetricsRead, true
		}
	case ObjSettings:
		switch act {
		case ActRead:
			return true, CapSystemSettingsRead, true
		case ActWrite:
			return true, CapSystemSettingsWrite, true
		}
	case ObjNodes:
		switch act {
		case ActRead:
			return true, CapSystemNodesRead, true
		case ActWrite:
			return true, CapSystemNodesWrite, true
		}
	case ObjJoin:
		switch act {
		case ActReveal:
			return true, CapSystemJoinReveal, true
		case ActConfigure:
			return true, CapSystemJoinConfigure, true
		case ActRotate:
			return true, CapSystemJoinRotate, true
		}
	}
	if dom == DomainSystem {
		return true, 0, false
	}
	return false, 0, false
}

// PermissionToCasbin retains tuple translation for callers using (obj, act).
func PermissionToCasbin(perm string) (systemScoped bool, obj, act string, ok bool) {
	switch perm {
	case Execute:
		return false, ObjSandbox, ActExecute, true
	case Read:
		return false, ObjFiles, ActRead, true
	case Write:
		return false, ObjFiles, ActWrite, true
	case DeleteWorkspace:
		return false, ObjWorkspaces, ActDelete, true
	case Metrics:
		return true, ObjMetrics, ActRead, true
	case GroupsRead:
		return false, ObjGroups, ActRead, true
	case GroupsWrite:
		return true, ObjGroups, ActManage, true
	case TokensRead:
		return false, ObjTokens, ActRead, true
	case TokensWrite:
		return false, ObjTokens, ActWrite, true
	case AuditRead:
		return false, ObjAudit, ActRead, true
	case Monitor:
		return false, ObjOverview, ActRead, true
	case Policies:
		return false, ObjPolicies, ActWrite, true
	case StopTasks:
		return false, ObjTasks, ActStop, true
	case SettingsRead:
		return true, CapObj(ObjSettings), ActRead, true
	case Settings:
		return true, CapObj(ObjSettings), ActWrite, true
	case NodesRead:
		return true, ObjNodes, ActRead, true
	case NodesWrite:
		return true, ObjNodes, ActWrite, true
	case JoinReveal:
		return true, ObjJoin, ActReveal, true
	case JoinConfigure:
		return true, ObjJoin, ActConfigure, true
	case JoinRotate:
		return true, ObjJoin, ActRotate, true
	default:
		return false, "", "", false
	}
}

func CapObj(s string) string { return s }

var (
	ErrIdentityNotFound = errors.New("identity not found")
	SpacePermissions    = []string{Execute, Read, Write, DeleteWorkspace}
	RolePermissions     = map[string][]string{
		Business: {Execute, Read, Write, DeleteWorkspace, Metrics},
		Admin:    {GroupsRead, GroupsWrite, TokensRead, TokensWrite, AuditRead, Monitor, Policies, SettingsRead, Settings, StopTasks, NodesRead, NodesWrite, JoinReveal, JoinConfigure, JoinRotate},
	}
)

func MasterPermissions() []string {
	out := make([]string, 0, len(RolePermissions[Business])+len(RolePermissions[Admin]))
	out = append(out, RolePermissions[Business]...)
	out = append(out, RolePermissions[Admin]...)
	return out
}

func PermissionsForRole(role string) []string {
	switch role {
	case sandbox.RoleSuperadmin:
		return MasterPermissions()
	case sandbox.RoleGroupAdmin:
		return []string{
			Execute, Read, Write, DeleteWorkspace,
			GroupsRead, TokensRead, TokensWrite, AuditRead, Monitor, Policies, StopTasks,
		}
	case sandbox.RoleGroupRunner:
		return slices.Clone(SpacePermissions)
	case sandbox.RoleGroupViewer:
		return []string{GroupsRead, AuditRead, Monitor}
	default:
		return nil
	}
}

// ParseStructuredToken extracts the 8-char lowercase hex public ID from "rb_<8hex>_<secret>".
func ParseStructuredToken(raw string) (pubID string, ok bool) {
	if len(raw) < 13 || !strings.HasPrefix(raw, "rb_") || raw[11] != '_' {
		return "", false
	}
	idPart := raw[3:11]
	for i := 0; i < 8; i++ {
		ch := idPart[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return "", false
		}
	}
	return idPart, true
}

// MaskTokenPreview returns the public non-secret identifier (e.g. "rb_a81f02c9") for structured
// tokens, or a masked prefix+tail preview for custom user-supplied RUNBOX_TOKEN strings.
func MaskTokenPreview(raw string) string {
	raw = strings.TrimSpace(raw)
	if pubID, ok := ParseStructuredToken(raw); ok {
		return "rb_" + pubID
	}
	if len(raw) <= 8 {
		return "***"
	}
	return raw[:3] + "..." + raw[len(raw)-3:]
}

// HasGlobMeta reports whether pattern contains wildcard metacharacters.
func HasGlobMeta(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[]")
}

// ValidScopePattern validates an exact identifier or glob pattern (compiled with ':' boundary safety).
func ValidScopePattern(pattern string) bool {
	if pattern == "" || len(pattern) > 128 || pattern == "." || pattern == ".." {
		return false
	}
	for _, r := range pattern {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'),
			r == '-', r == '_', r == '.', r == ':', r == '*', r == '?':
		default:
			return false
		}
	}
	_, err := glob.Compile(pattern, ':')
	return err == nil
}

// MatchScopePatterns evaluates target against exact names or pre-validated glob patterns.
func MatchScopePatterns(patterns []string, target string) bool {
	for _, pat := range patterns {
		if pat == DomainWildcard || pat == target {
			return true
		}
		if HasGlobMeta(pat) {
			if g, err := glob.Compile(pat, ':'); err == nil && g.Match(target) {
				return true
			}
		}
	}
	return false
}

type Grant struct {
	sandbox.SpaceSpec
	Label       string     `json:"label,omitempty"`
	Role        string     `json:"role,omitempty"`
	Groups      []string   `json:"groups,omitempty"`
	Purpose     string     `json:"purpose,omitempty"`
	Permissions []string   `json:"permissions,omitempty"`
	Namespaces  []string   `json:"namespaces,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type Token struct {
	Revocation   *sandbox.RevocationStatus `json:"revocation,omitempty"`
	ID           string                    `json:"id"`
	IsMaster     bool                      `json:"is_master,omitempty"`
	TokenPreview string                    `json:"token_preview,omitempty"`
	GraceUntil   *time.Time                `json:"grace_until,omitempty"`
	ReplacedBy   string                    `json:"replaced_by,omitempty"`
	Digest       string                    `json:"-"`
	Grant
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type Credential struct {
	Token
	Secret string `json:"token"`
}

func (g Grant) IsSuperadmin() bool {
	return g.Role == sandbox.RoleSuperadmin || (g.Purpose == Master && g.Role == "")
}

func (g Grant) Allows(namespace string) bool {
	if len(g.Namespaces) == 0 || slices.Contains(g.Namespaces, DomainWildcard) {
		return true
	}
	return MatchScopePatterns(g.Namespaces, namespace)
}

func (g Grant) AllowsGroup(group string) bool {
	if group == "" {
		group = DefaultGroup
	}
	if g.IsSuperadmin() || slices.Contains(g.Groups, DomainWildcard) {
		return true
	}
	if len(g.Groups) > 0 {
		return MatchScopePatterns(g.Groups, group)
	}
	if g.Name != "" && g.Name != DefaultGroup {
		return g.Name == group
	}
	return group == DefaultGroup || len(g.Namespaces) == 0
}

func (g Grant) Has(permission string) bool {
	if permission == "" || g.IsSuperadmin() {
		return true
	}
	sys, bit, ok := PermissionBit(permission)
	if ok {
		sysMask, grpMask := RoleCapMasks(g)
		if sys {
			return sysMask.Has(bit)
		}
		return grpMask.Has(bit)
	}
	return slices.Contains(g.Permissions, permission)
}

func (g Grant) Covers(target Grant) bool {
	if g.IsSuperadmin() {
		return true
	}
	if target.IsSuperadmin() {
		return false
	}
	if len(g.Groups) > 0 && !slices.Contains(g.Groups, DomainWildcard) {
		targetGroups := target.EffectiveGroups()
		if len(targetGroups) == 0 || slices.Contains(targetGroups, DomainWildcard) {
			return false
		}
		for _, tg := range targetGroups {
			if HasGlobMeta(tg) {
				if !slices.Contains(g.Groups, tg) {
					return false
				}
			} else if !MatchScopePatterns(g.Groups, tg) {
				return false
			}
		}
	}
	if len(g.Namespaces) == 0 || slices.Contains(g.Namespaces, DomainWildcard) {
		return true
	}
	if len(target.Namespaces) == 0 || slices.Contains(target.Namespaces, DomainWildcard) {
		return false
	}
	for _, ns := range target.Namespaces {
		if HasGlobMeta(ns) {
			if !slices.Contains(g.Namespaces, ns) {
				return false
			}
		} else if !g.Allows(ns) {
			return false
		}
	}
	return true
}

func (g Grant) EffectiveGroups() []string {
	if g.IsSuperadmin() || slices.Contains(g.Groups, DomainWildcard) {
		return []string{DomainWildcard}
	}
	if len(g.Groups) > 0 {
		return g.Groups
	}
	if g.Name != "" {
		return []string{g.Name}
	}
	return []string{DefaultGroup}
}

func NormalizeGroupNetwork(sp *sandbox.GroupSpec) error {
	sp.NetworkMode = strings.ToLower(strings.TrimSpace(sp.NetworkMode))
	if !sandbox.ValidGroupNetworkMode(sp.NetworkMode) {
		return sandbox.BadRequest("network_mode must be public_only, none or full")
	}
	switch {
	case sp.NetworkMode == sandbox.GroupNetworkNone:
		sp.NetworkNone = true
	case sp.NetworkMode == sandbox.GroupNetworkPublicOnly || sp.NetworkMode == sandbox.GroupNetworkFull:
		sp.NetworkNone = false
	case sp.NetworkNone:
		sp.NetworkMode = sandbox.GroupNetworkNone
	}
	return nil
}

func ValidateSpaceSpec(sp *sandbox.SpaceSpec, allowDefault bool) error {
	sp.Name = strings.TrimSpace(sp.Name)
	sp.Description = strings.TrimSpace(sp.Description)
	if len(sp.Description) > 256 {
		return sandbox.BadRequest("description must not exceed 256 characters")
	}
	if sp.Name != "" {
		if (!allowDefault && sp.Name == DefaultGroup) || sp.Name == "admin" || sp.Name == DomainSystem || !sandbox.ValidNamespace(sp.Name) {
			return sandbox.BadRequest("group name must be a valid identifier (cannot be 'default', 'admin' or '_system')")
		}
	}
	sp.WorkspaceDir = strings.TrimSpace(sp.WorkspaceDir)
	if sp.WorkspaceDir != "" {
		if strings.ContainsRune(sp.WorkspaceDir, 0) {
			return sandbox.BadRequest("invalid workspace_dir")
		}
		sp.WorkspaceDir = filepath.Clean(sp.WorkspaceDir)
	}
	sp.Isolation = strings.TrimSpace(sp.Isolation)
	if sp.Isolation != "" && !sandbox.ValidIsolation(sp.Isolation) {
		return sandbox.BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	sp.Image = strings.TrimSpace(sp.Image)
	if strings.ContainsAny(sp.Image, " \t\r\n") {
		return sandbox.BadRequest("image must not contain whitespace")
	}
	if err := NormalizeGroupNetwork(sp); err != nil {
		return err
	}
	sp.Runtime = strings.TrimSpace(sp.Runtime)
	if sp.Runtime != "" && sp.Runtime != sandbox.RuntimeRunc && sp.Runtime != sandbox.RuntimeRunsc {
		return sandbox.BadRequest("runtime must be runc or runsc")
	}
	if sp.CPUs < 0 || sp.CPUs > 256 {
		return sandbox.BadRequest("cpus must be between 0 and 256")
	}
	if (sp.MemoryMB != 0 && sp.MemoryMB < 64) || sp.MemoryMB > 1<<20 {
		return sandbox.BadRequest("memory_mb must be 0 or >= 64")
	}
	if (sp.PIDs != 0 && sp.PIDs < 16) || sp.PIDs > 1<<20 {
		return sandbox.BadRequest("pids must be 0 or >= 16")
	}
	if sp.IdleTTLSeconds < 0 || sp.DefaultTimeoutSeconds < 0 || sp.MaxUploadBytes < 0 || sp.RetentionSeconds < 0 {
		return sandbox.BadRequest("group limits must not be negative")
	}
	return nil
}

func ValidateGroupSpec(sp *sandbox.GroupSpec, allowDefault bool) error {
	if strings.TrimSpace(sp.Name) == "" {
		return sandbox.BadRequest("group name is required")
	}
	if err := ValidateSpaceSpec(sp, allowDefault); err != nil {
		return err
	}
	if sp.NetworkMode == "" {
		sp.NetworkMode = sandbox.GroupNetworkPublicOnly
	}
	return nil
}

func validateGroupPatterns(groups []string, allowWildcardAll bool) ([]string, error) {
	if len(groups) > 128 {
		return nil, sandbox.BadRequest("too many groups")
	}
	out := make([]string, 0, len(groups))
	for _, raw := range groups {
		grp := strings.TrimSpace(raw)
		if grp == "" {
			continue
		}
		if grp == DomainWildcard {
			if !allowWildcardAll {
				return nil, sandbox.BadRequest("wildcard '*' group requires superadmin role")
			}
			return []string{DomainWildcard}, nil
		}
		if grp == "admin" || grp == DomainSystem || !ValidScopePattern(grp) {
			return nil, sandbox.BadRequest(fmt.Sprintf("invalid group pattern %q", grp))
		}
		if !slices.Contains(out, grp) {
			out = append(out, grp)
		}
	}
	if len(out) == 0 {
		return nil, sandbox.BadRequest("at least one valid group is required")
	}
	return out, nil
}

func validateNamespacePatterns(namespaces []string) ([]string, error) {
	if len(namespaces) > 256 {
		return nil, sandbox.BadRequest("too many namespaces")
	}
	if len(namespaces) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(namespaces))
	for _, raw := range namespaces {
		ns := strings.TrimSpace(raw)
		if ns == DomainWildcard {
			return nil, nil
		}
		if !ValidScopePattern(ns) {
			return nil, sandbox.BadRequest("invalid or duplicate namespace")
		}
		if slices.Contains(out, ns) {
			return nil, sandbox.BadRequest("invalid or duplicate namespace")
		}
		out = append(out, ns)
	}
	return out, nil
}

func (g *Grant) NormalizeAndValidate(isMaster bool, checkExpiry bool) error {
	g.Label = strings.TrimSpace(g.Label)
	if len(g.Label) > 128 {
		return sandbox.BadRequest("label must not exceed 128 characters")
	}
	g.Role = strings.TrimSpace(g.Role)
	if isMaster {
		g.Name = DefaultGroup
		g.Role = sandbox.RoleSuperadmin
		g.Groups = []string{DomainWildcard}
		g.Purpose = Master
		g.Permissions = MasterPermissions()
		g.Namespaces = nil
		return ValidateSpaceSpec(&g.SpaceSpec, true)
	}
	if checkExpiry && g.ExpiresAt != nil && !g.ExpiresAt.After(time.Now()) {
		return sandbox.BadRequest("expires_at must be in the future")
	}

	if g.Role != "" {
		if !sandbox.ValidTokenRole(g.Role) {
			return sandbox.BadRequest("role must be superadmin, group_admin, group_runner or group_viewer")
		}
		if err := ValidateSpaceSpec(&g.SpaceSpec, true); err != nil {
			return err
		}
		switch g.Role {
		case sandbox.RoleSuperadmin:
			g.Groups = []string{DomainWildcard}
			g.Purpose = Master
		case sandbox.RoleGroupAdmin, sandbox.RoleGroupRunner, sandbox.RoleGroupViewer:
			rawGroups := g.Groups
			if len(rawGroups) == 0 {
				if g.Name != "" {
					rawGroups = []string{g.Name}
				} else {
					rawGroups = []string{DefaultGroup}
				}
			}
			allowStar := g.Role == sandbox.RoleGroupViewer && g.Label == "env:readonly"
			norm, err := validateGroupPatterns(rawGroups, allowStar)
			if err != nil {
				return err
			}
			g.Groups = norm
			switch g.Role {
			case sandbox.RoleGroupAdmin:
				g.Purpose = Master
			case sandbox.RoleGroupRunner:
				g.Purpose = Business
			case sandbox.RoleGroupViewer:
				g.Purpose = Admin
			}
		}
		basePerms := PermissionsForRole(g.Role)
		if g.Role == sandbox.RoleGroupViewer && g.Label == "env:readonly" {
			basePerms = append(slices.Clone(basePerms), Read, Metrics)
			g.Purpose = Master
		}
		g.Permissions = basePerms
		if len(g.Groups) == 1 && !HasGlobMeta(g.Groups[0]) && g.Name == "" {
			g.Name = g.Groups[0]
		}
		nsNorm, err := validateNamespacePatterns(g.Namespaces)
		if err != nil {
			return err
		}
		g.Namespaces = nsNorm
		return nil
	}

	// Backwards-compatible legacy SpaceSpec or custom Purpose/Permissions token grant.
	if !checkExpiry && strings.TrimSpace(g.Name) == DefaultGroup {
		g.Name = ""
	}
	if err := ValidateSpaceSpec(&g.SpaceSpec, false); err != nil {
		return err
	}
	if g.Name != "" {
		if g.Purpose == "" {
			g.Purpose = Business
		}
		if g.Purpose != Business {
			return sandbox.BadRequest("space tokens must have business purpose")
		}
		if len(g.Permissions) == 0 {
			g.Permissions = slices.Clone(SpacePermissions)
		}
		if len(g.Namespaces) > 0 && (len(g.Namespaces) != 1 || g.Namespaces[0] != g.Name) {
			return sandbox.BadRequest("space token namespaces must match space name")
		}
		g.Role = sandbox.RoleGroupRunner
		g.Groups = []string{g.Name}
	}
	if g.Purpose == Master {
		return sandbox.BadRequest("master tokens can only be configured via RUNBOX_TOKEN or superadmin role")
	}
	allowed := RolePermissions[g.Purpose]
	if len(g.Permissions) == 0 || len(g.Permissions) > len(allowed) || len(g.Namespaces) > 256 {
		return sandbox.BadRequest("invalid purpose, permissions or namespaces")
	}
	for i, p := range g.Permissions {
		if !slices.Contains(allowed, p) || slices.Contains(g.Permissions[:i], p) {
			return sandbox.BadRequest("invalid or duplicate permission")
		}
		if len(g.Namespaces) > 0 {
			switch p {
			case Metrics, GroupsWrite, SettingsRead, Settings, NodesRead, NodesWrite, JoinReveal, JoinConfigure, JoinRotate:
				return sandbox.BadRequest("global permission requires an unrestricted namespace scope")
			}
		}
	}
	nsNorm, err := validateNamespacePatterns(g.Namespaces)
	if err != nil {
		return err
	}
	g.Namespaces = nsNorm
	if len(g.Groups) > 0 {
		norm, err := validateGroupPatterns(g.Groups, false)
		if err != nil {
			return err
		}
		g.Groups = norm
	}
	return nil
}

func (t Token) Active(now time.Time) bool {
	if t.ExpiresAt != nil && !t.ExpiresAt.After(now) {
		return false
	}
	if t.RevokedAt == nil {
		return true
	}
	return t.GraceUntil != nil && t.GraceUntil.After(now)
}

func (t Token) IsSuperadmin() bool {
	return t.IsMaster || t.Role == sandbox.RoleSuperadmin || (t.Purpose == Master && t.Role == "")
}

func (t Token) CanAccess(purpose string) bool {
	if t.IsSuperadmin() || t.Role == sandbox.RoleGroupAdmin || (t.Role == sandbox.RoleGroupViewer && t.Label == "env:readonly") {
		return true
	}
	switch t.Role {
	case sandbox.RoleGroupRunner:
		return purpose == Business
	case sandbox.RoleGroupViewer:
		return purpose == Admin
	default:
		return t.Purpose == Master || t.Purpose == purpose
	}
}

func (t Token) Has(permission string) bool {
	if permission == "" || t.IsSuperadmin() {
		return true
	}
	return t.Grant.Has(permission)
}

func (t Token) Allows(namespace string) bool {
	if t.IsSuperadmin() {
		return true
	}
	return t.Grant.Allows(namespace)
}

func (t Token) AllowsGroup(group string) bool {
	if t.IsSuperadmin() {
		return true
	}
	return t.Grant.AllowsGroup(group)
}

func (t Token) Covers(target Grant) bool {
	if t.IsSuperadmin() {
		return true
	}
	return t.Grant.Covers(target)
}

func (t Token) MayManage(target Grant) bool {
	if t.IsSuperadmin() {
		return true
	}
	if target.IsSuperadmin() {
		return false
	}
	if !t.CanAccess(Admin) || !t.Has(TokensWrite) || !t.Covers(target) {
		return false
	}
	if t.ExpiresAt != nil && (target.ExpiresAt == nil || target.ExpiresAt.After(*t.ExpiresAt)) {
		return false
	}
	if target.WorkspaceDir != "" || target.Image != "" || target.CPUs > 0 || target.MemoryMB > 0 || target.PIDs > 0 || target.Runtime != "" || target.Isolated {
		return false
	}
	sysSelf, grpSelf := RoleCapMasks(t.Grant)
	sysTgt, grpTgt := RoleCapMasks(target)
	return sysSelf.Has(sysTgt) && grpSelf.Has(grpTgt)
}

func (t Token) ToPermissions() caller.Permissions {
	return caller.Permissions{
		ID:          t.ID,
		Name:        t.Name,
		Role:        t.Role,
		Groups:      t.EffectiveGroups(),
		IsMaster:    t.IsSuperadmin(),
		Permissions: t.Permissions,
		Namespaces:  t.Namespaces,
		SpaceSpec:   t.SpaceSpec,
	}
}

func GroupNotFoundError(name string) *sandbox.Error {
	return sandbox.NewError(http.StatusNotFound, "group_not_found", fmt.Sprintf("group %q does not exist", name))
}

type IdentityRecord struct {
	Key          string
	Group        string
	Namespace    *string
	WorkspaceDir string
	UID          int64
	CreatedAt    time.Time
	LastSeenAt   time.Time
}

type NamespaceCount struct {
	Group     string
	Namespace *string
	Total     int
}

type Authenticator interface {
	Authenticate(raw, purpose string) (Token, error)
	Resume(rawDigest, purpose string) (Token, error)
	ResumeByID(tokenID, purpose string) (Token, error)
	Enforce(sub, dom, obj, act string) bool
	EnforceCap(sub, dom string, required CapMask) bool
	LookupGroup(name string) (sandbox.GroupInfo, bool)
	LookupSpace(name string) (sandbox.SpaceSpec, bool)
	ResolveGroup(tok Token, requested string) (sandbox.GroupInfo, error)
	AllowedGroups(tok Token) (all bool, groups []string)
	ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error)
	IsTokenActive(ctx context.Context, tokenID string) (bool, error)
}

type IdentityDirectory interface {
	AllIdentities() ([]IdentityRecord, error)
	Assign(c caller.Caller) (int, error)
	Release(key string, reap func(int) error) error
	Lookup(key string) (int, bool)
	LookupDir(key string) string
	LookupGroup(key string) string
	LookupNamespace(key string) string
	CustomWorkspaces() map[string]int
	Touch(key string)
	LastSeen(key string) time.Time
	IdleBefore(cutoff time.Time) []string
	GetIdentity(ctx context.Context, key string) (IdentityRecord, error)
	NamespaceCounts(ctx context.Context, scope []string) ([]NamespaceCount, error)
	NamespaceCountsScoped(ctx context.Context, groups []string, namespaces []string) ([]NamespaceCount, error)
	IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]IdentityRecord, error)
	IdentityPageScoped(ctx context.Context, groups []string, namespaces []string, after string, limit int) ([]IdentityRecord, error)
	GroupCounts(ctx context.Context) (map[string]int, error)
	HasTokensTable(ctx context.Context) bool
}
