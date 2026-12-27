package contract

type capability struct {
	name           string
	system         bool
	object, action string
	bit            CapMask
}

// An unnamed capability is granted through a role only.
var capabilities = [...]capability{
	{Execute, false, ObjSandbox, ActExecute, CapSandboxExec},
	{Read, false, ObjFiles, ActRead, CapFilesRead},
	{Write, false, ObjFiles, ActWrite, CapFilesWrite},
	{DeleteWorkspace, false, ObjWorkspaces, ActDelete, CapWorkspacesDelete},
	{Metrics, true, ObjMetrics, ActRead, CapSystemMetricsRead},
	{GroupsRead, false, ObjGroups, ActRead, CapGroupsRead},
	{GroupsWrite, true, ObjGroups, ActManage, CapSystemGroupsManage},
	{TokensRead, false, ObjTokens, ActRead, CapTokensRead},
	{TokensWrite, false, ObjTokens, ActWrite, CapTokensWrite},
	{AuditRead, false, ObjAudit, ActRead, CapAuditRead},
	{Monitor, false, ObjOverview, ActRead, CapOverviewRead},
	{Policies, false, ObjPolicies, ActWrite, CapPoliciesWrite},
	{StopTasks, false, ObjTasks, ActStop, CapTasksStop},
	{SettingsRead, true, ObjSettings, ActRead, CapSystemSettingsRead},
	{Settings, true, ObjSettings, ActWrite, CapSystemSettingsWrite},
	{NodesRead, true, ObjNodes, ActRead, CapSystemNodesRead},
	{NodesWrite, true, ObjNodes, ActWrite, CapSystemNodesWrite},
	{JoinReveal, true, ObjJoin, ActReveal, CapSystemJoinReveal},
	{JoinConfigure, true, ObjJoin, ActConfigure, CapSystemJoinConfigure},
	{JoinRotate, true, ObjJoin, ActRotate, CapSystemJoinRotate},

	{"", false, ObjAdmin, ActAccess, CapAdminAccess},
	{"", false, ObjTasks, ActRead, CapTasksRead},
	{"", false, ObjPolicies, ActRead, CapPoliciesRead},
}

type objectAction struct{ object, action string }

var byPermission, byAction = capabilityIndexes()

func capabilityIndexes() (map[string]capability, map[objectAction]capability) {
	names := make(map[string]capability, len(capabilities))
	actions := make(map[objectAction]capability, len(capabilities))
	for _, cap := range capabilities {
		if cap.name != "" {
			names[cap.name] = cap
		}
		actions[objectAction{cap.object, cap.action}] = cap
	}
	return names, actions
}

func PermissionBit(perm string) (systemScoped bool, bit CapMask, ok bool) {
	c, ok := byPermission[perm]
	return c.system, c.bit, ok
}

func PermissionAction(perm string) (systemScoped bool, obj, act string, ok bool) {
	c, ok := byPermission[perm]
	return c.system, c.object, c.action, ok
}

func ObjectActionBit(dom, obj, act string) (systemScoped bool, bit CapMask, ok bool) {
	c, ok := byAction[objectAction{obj, act}]
	if !ok {
		return dom == DomainSystem, 0, false
	}
	return c.system, c.bit, true
}
