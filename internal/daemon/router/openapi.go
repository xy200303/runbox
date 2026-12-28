package router

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/google/jsonschema-go/jsonschema"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	authdto "github.com/xy200303/runbox/internal/daemon/module/auth/dto"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (s *Server) adminSpecification(hasCluster bool) gin.HandlerFunc {
	document := sync.OnceValues(func() ([]byte, error) {
		return adminOpenAPI(s.cfg.Version, hasCluster, s.cfg.AdminUIEnabled)
	})
	return func(c *gin.Context) {
		data, err := document()
		if err != nil {
			httpx.Fail(c, s.log, err)
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	}
}

type adminEndpoint struct {
	method, path, operation, permission, input, output string
}

type cleanupRequestSchema struct {
	RetentionSeconds int `json:"retention_seconds"`
}

func managementEndpoints(cluster, adminUI bool) []adminEndpoint {
	events := authcontract.Monitor
	if cluster {
		events += "|" + authcontract.NodesRead
	}
	routes := []adminEndpoint{
		{"get", "/openapi.json", "getAdminSpecification", "", "", "OpenAPI"},
		{"get", "/insights", "getInsights", authcontract.Monitor, "", "Insights"},
		{"get", "/identities/{hash}/files", "browseWorkspace", authcontract.Monitor, "", "DirectoryPage"},
		{"post", "/identities/{hash}/files", "manageWorkspaceFiles", authcontract.Monitor, "FileOperation", "FileResults"},
		{"post", "/identities/{hash}/transfers", "presignWorkspaceFile", authcontract.Monitor, "WorkspaceTransferRequest", "WorkspaceTransfer"},
		{"get", "/identities/{hash}/text", "readWorkspaceText", authcontract.Monitor, "", "WorkspaceText"},
		{"put", "/identities/{hash}/text", "writeWorkspaceText", authcontract.Monitor, "WorkspaceText", ""},
		{"get", "/overview", "getOverview", authcontract.Monitor, "", "Overview"},
		{"get", "/events", "watchEvents", events, "", "Stream"},
		{"get", "/namespaces", "listNamespaces", authcontract.Monitor, "", "Namespaces"},
		{"get", "/identities", "listIdentities", authcontract.Monitor, "", "IdentityPage"},
		{"get", "/tasks", "listTasks", authcontract.Monitor, "", "Tasks"},
		{"post", "/tasks/{id}/stop", "stopTask", authcontract.StopTasks, "", "Task"},
		{"get", "/groups", "listGroups", authcontract.GroupsRead, "", "Groups"},
		{"get", "/groups/{name}/mounts", "listMounts", authcontract.GroupsRead, "", "MountList"},
		{"put", "/groups/{name}/mounts", "ensureMount", authcontract.GroupsRead, "Mount", ""},
		{"delete", "/groups/{name}/mounts", "deleteMount", authcontract.GroupsRead, "", ""},
		{"get", "/groups/{name}/shared", "listShared", authcontract.GroupsRead, "", "DirectoryPage"},
		{"post", "/groups/{name}/shared", "manageShared", authcontract.GroupsRead, "FileOperation", "FileResults"},
		{"get", "/groups/{name}/shared/file", "downloadShared", authcontract.GroupsRead, "", "Binary"},
		{"put", "/groups/{name}/shared/file", "uploadShared", authcontract.GroupsRead, "Binary", ""},
		{"get", "/groups/{name}/shared/text", "readSharedText", authcontract.GroupsRead, "", "WorkspaceText"},
		{"put", "/groups/{name}/shared/text", "writeSharedText", authcontract.GroupsRead, "WorkspaceText", ""},
		{"get", "/groups/{name}", "getGroup", authcontract.GroupsRead, "", "GroupInfo"},
		{"post", "/groups", "createGroup", authcontract.GroupsWrite, "GroupSpec", "GroupInfo"},
		{"patch", "/groups/{name}", "updateGroup", authcontract.GroupsWrite, "GroupPatch", "GroupInfo"},
		{"delete", "/groups/{name}", "deleteGroup", authcontract.GroupsWrite, "", ""},
		{"get", "/tokens", "listTokens", authcontract.TokensRead, "", "Tokens"},
		{"post", "/tokens", "createToken", authcontract.TokensWrite, "TokenGrant", "IssuedToken"},
		{"patch", "/tokens/{id}", "updateToken", authcontract.TokensWrite, "TokenPatch", "TokenInfo"},
		{"post", "/tokens/{id}/rotate", "rotateToken", authcontract.TokensWrite, "", "IssuedToken"},
		{"delete", "/tokens/{id}", "revokeToken", authcontract.TokensWrite, "", ""},
		{"get", "/audit", "listAudit", authcontract.AuditRead, "", "Audit"},
		{"post", "/settings/preview", "previewCleanup", authcontract.SettingsRead, "CleanupRequest", "CleanupPreview"},
		{"get", "/settings", "getSettings", authcontract.SettingsRead, "", "Settings"},
		{"patch", "/settings", "updateSettings", authcontract.Settings, "SettingsPatch", "Settings"},
	}
	for _, scope := range []struct{ path, name string }{
		{"/policies/default", "Default"},
		{"/namespaces/{namespace}/policy", "Namespace"},
		{"/identities/{hash}/policy", "Identity"},
	} {
		routes = append(routes,
			adminEndpoint{"get", scope.path, "get" + scope.name + "Policy", authcontract.Monitor + "|" + authcontract.Policies, "", "ResourcePolicy"},
			adminEndpoint{"patch", scope.path, "update" + scope.name + "Policy", authcontract.Policies, "PolicyPatch", "ResourcePolicy"},
		)
	}
	if cluster {
		routes = append(routes,
			adminEndpoint{"get", "/cluster/join", "getJoin", authcontract.NodesRead, "", "JoinConfig"},
			adminEndpoint{"patch", "/cluster/join", "updateJoin", authcontract.JoinConfigure, "JoinUpdate", "JoinConfig"},
			adminEndpoint{"post", "/cluster/join/reveal", "revealJoin", authcontract.JoinReveal, "", "JoinSecret"},
			adminEndpoint{"post", "/cluster/join/rotate", "rotateJoin", authcontract.JoinRotate, "", "JoinConfig"},
			adminEndpoint{"get", "/nodes", "listNodes", authcontract.NodesRead, "", "Nodes"},
			adminEndpoint{"post", "/nodes/{id}/approve", "approveNode", authcontract.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/drain", "drainNode", authcontract.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/resume", "resumeNode", authcontract.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/migrate", "migrateWorkspaces", authcontract.NodesWrite, "WorkspaceMigration", "WorkspaceMigrationResult"},
			adminEndpoint{"delete", "/nodes/{id}", "removeNode", authcontract.NodesWrite, "", ""},
		)
	}
	if adminUI {
		routes = append(routes,
			adminEndpoint{"get", "/session", "currentSession", "", "", "AdminSession"},
			adminEndpoint{"post", "/session", "login", "", "", "AdminSession"},
			adminEndpoint{"delete", "/session", "logout", "", "", ""},
		)
	}
	return routes
}

func adminSchemas(cluster, adminUI bool) (gin.H, error) {
	types := gin.H{
		"CleanupRequest": cleanupRequestSchema{},
		"CleanupPreview": sandbox.CleanupPreview{},
		"Error":          sandbox.Error{},
		"Settings":       sandbox.Settings{},
		"GroupSpec":      sandbox.GroupSpec{},
		"GroupPatch":     sandbox.GroupPatch{},
		"Mount":          sandbox.Mount{},
		"MountList":      sandbox.MountList{},
		"GroupInfo":      sandbox.GroupInfo{},
		"Groups": struct {
			Groups []sandbox.GroupInfo `json:"groups"`
		}{},
		"TokenGrant":               sandbox.TokenGrant{},
		"TokenPatch":               sandbox.TokenPatch{},
		"SpacePatch":               sandbox.SpacePatch{},
		"TokenInfo":                sandbox.TokenInfo{},
		"IssuedToken":              sandbox.IssuedToken{},
		"ResourcePolicy":           sandbox.ResourcePolicy{},
		"Overview":                 sandbox.Overview{},
		"Insights":                 sandbox.Insights{},
		"DirectoryPage":            sandbox.DirectoryPage{},
		"WorkspaceText":            sandbox.WorkspaceText{},
		"FileOperation":            sandbox.FileOperation{},
		"FileResults":              sandbox.FileResults{},
		"WorkspaceTransferRequest": sandbox.WorkspaceTransferRequest{}, "WorkspaceTransfer": sandbox.WorkspaceTransfer{},
		"IdentityPage": sandbox.IdentityPage{},
		"Task":         sandbox.TaskInfo{},
		"Tasks": struct {
			Tasks   []sandbox.TaskInfo `json:"tasks"`
			Partial bool               `json:"partial,omitempty"`
		}{},
		"Tokens": struct {
			Tokens []sandbox.TokenInfo `json:"tokens"`
		}{},
		"Audit": struct {
			Events []sandbox.AuditEvent `json:"events"`
		}{},
		"Namespaces": struct {
			Namespaces []sandbox.NamespaceInfo `json:"namespaces"`
			Partial    bool                    `json:"partial,omitempty"`
		}{},
	}
	if adminUI {
		types["AdminSession"] = authdto.SessionView{}
	}
	if cluster {
		types["JoinConfig"] = sandbox.JoinConfig{}
		types["JoinSecret"] = sandbox.JoinSecret{}
		types["JoinUpdate"] = sandbox.JoinUpdate{}
		types["Nodes"] = struct {
			Nodes []sandbox.NodeStatus `json:"nodes"`
		}{}
		types["WorkspaceMigration"] = sandbox.WorkspaceMigration{}
		types["WorkspaceMigrationResult"] = sandbox.WorkspaceMigrationResult{}
	}
	schemas := gin.H{"OpenAPI": gin.H{"type": "object", "additionalProperties": true}}
	for name, model := range types {
		schema, err := jsonschema.ForType(reflect.TypeOf(model), nil)
		if err != nil {
			return nil, err
		}
		schemas[name] = schema
	}
	patch := func(fields map[string]int64) gin.H {
		props := gin.H{}
		for name, upper := range fields {
			prop := gin.H{"type": []string{"integer", "null"}, "minimum": 0, "maximum": upper}
			switch name {
			case "retention_seconds", "sweep_interval_seconds":
				prop["minimum"] = 1
			case "network_mode":
				prop["description"] = "0 open, 1 deny, 2 allowlist, 3 public only"
			case "memory_swap_max_bytes":
				prop["description"] = "Zero disables swap"
			case "max_stdout_bytes":
				prop["not"] = gin.H{"type": "integer", "minimum": 1, "maximum": 1023}
			case "memory_high_bytes", "memory_max_bytes":
				prop["not"] = gin.H{"type": "integer", "minimum": 1, "maximum": 4095}
			case "cpu_millis":
				prop["not"] = gin.H{"type": "integer", "minimum": 1, "maximum": 9}
			}
			props[name] = prop
		}
		return gin.H{
			"type":                 "object",
			"additionalProperties": false,
			"minProperties":        1,
			"properties":           props,
			"description":          "Only included fields change. Use null to inherit the parent value.",
		}
	}
	schemas["SettingsPatch"] = patch(map[string]int64{
		"retention_seconds":        9223372036,
		"sweep_interval_seconds":   9223372036,
		"max_concurrency":          4096,
		"max_identity_concurrency": 4096,
		"max_queue":                4096,
		"min_free_bytes":           1<<63 - 1,
		"min_free_inodes":          1<<63 - 1,
	})
	schemas["PolicyPatch"] = patch(map[string]int64{
		"max_identity_concurrency":         4096,
		"max_timeout_seconds":              9223372036,
		"max_stdout_bytes":                 1<<31 - 1,
		"max_upload_bytes":                 1<<53 - 1,
		"memory_high_bytes":                1<<53 - 1,
		"memory_max_bytes":                 1<<53 - 1,
		"memory_swap_max_bytes":            1<<53 - 1,
		"cpu_millis":                       1<<31 - 1,
		"cpu_weight":                       10000,
		"pids_max":                         1<<31 - 1,
		"max_session_idle_seconds":         9223372036,
		"max_session_lifetime_seconds":     9223372036,
		"network_mode":                     3,
		"network_ingress_bytes_per_second": 10_000_000_000,
		"network_egress_bytes_per_second":  10_000_000_000,
	})
	return schemas, nil
}

func adminOpenAPI(version string, cluster, adminUI bool) ([]byte, error) {
	if version == "" {
		version = sandbox.Version
	}
	schemas, err := adminSchemas(cluster, adminUI)
	if err != nil {
		return nil, err
	}
	schemes := gin.H{"ManagementToken": gin.H{"type": "http", "scheme": "bearer"}}
	if adminUI {
		schemes["AdminCookie"] = gin.H{"type": "apiKey", "in": "cookie", "name": authservice.SessionCookieHTTPS}
		schemes["CSRF"] = gin.H{"type": "apiKey", "in": "header", "name": "X-CSRF-Token"}
	}
	media := func(model string) gin.H {
		if model == "Binary" {
			return gin.H{"application/octet-stream": gin.H{"schema": gin.H{"type": "string", "format": "binary"}}}
		}
		return gin.H{"application/json": gin.H{"schema": gin.H{"$ref": "#/components/schemas/" + model}}}
	}
	paths := map[string]gin.H{}
	for _, ep := range managementEndpoints(cluster, adminUI) {
		security := []gin.H{{"ManagementToken": []string{}}}
		if adminUI && ep.operation != "login" {
			cookie := gin.H{"AdminCookie": []string{}}
			if ep.method != "get" {
				cookie["CSRF"] = []string{}
			}
			if ep.path == "/session" {
				security = nil
			}
			security = append(security, cookie)
		}
		status := "200"
		res := gin.H{"description": "Success"}
		switch ep.output {
		case "":
			status = "204"
		case "Stream":
			res["content"] = gin.H{"text/event-stream": gin.H{"schema": gin.H{"type": "string", "description": "Server-sent overview or cluster events"}}}
		default:
			res["content"] = media(ep.output)
			if ep.operation == "createToken" || ep.operation == "createGroup" || ep.operation == "presignWorkspaceFile" {
				status = "201"
			}
		}
		responses := gin.H{status: res, "default": gin.H{"description": "Runbox API error", "content": media("Error")}}
		op := gin.H{
			"operationId": ep.operation,
			"security":    security,
			"responses":   responses,
			"tags":        []string{strings.Split(ep.path, "/")[1]},
		}
		if ep.permission != "" {
			op["x-permissions-any"] = strings.Split(ep.permission, "|")
			op["description"] = "Requires " + strings.ReplaceAll(ep.permission, "|", " or ") + ". Namespace restrictions apply."
		}
		if ep.input != "" {
			op["requestBody"] = gin.H{"required": true, "content": media(ep.input)}
		}
		params := []gin.H{}
		for _, part := range strings.Split(ep.path, "/") {
			if strings.HasPrefix(part, "{") {
				name := strings.Trim(part, "{}")
				schema := gin.H{"type": "string", "minLength": 1}
				if name == "hash" {
					schema["pattern"] = "^[0-9a-f]{64}$"
				}
				params = append(params, gin.H{"name": name, "in": "path", "required": true, "schema": schema})
			}
		}
		switch ep.path {
		case "/insights", "/identities/{hash}/files", "/identities/{hash}/text", "/identities/{hash}/transfers", "/overview", "/tasks", "/namespaces", "/identities", "/events", "/audit":
			params = append(params, gin.H{
				"name":        "group",
				"in":          "query",
				"schema":      gin.H{"type": "string"},
				"description": "Omit for all permitted groups.",
			})
		}
		switch ep.path {
		case "/insights", "/identities/{hash}/files", "/identities/{hash}/text", "/identities/{hash}/transfers", "/overview", "/tasks", "/namespaces", "/identities", "/events":
			params = append(params, gin.H{
				"name":            "namespace",
				"in":              "query",
				"allowEmptyValue": true,
				"schema":          gin.H{"type": "string"},
				"description":     "Omit for all permitted namespaces. Empty selects unscoped identities.",
			})
		}
		if strings.HasPrefix(ep.path, "/groups/{name}/") {
			op["description"] = "Requires superadmin or group_admin for this entire group, without a namespace restriction."
			switch ep.operation {
			case "deleteMount":
				params = append(params, gin.H{"name": "target", "in": "query", "required": true, "schema": gin.H{"type": "string"}})
			case "manageShared":
				op["description"] = op["description"].(string) + " File actions also support ensure_dir and extract (ZIP to a new destination)."
			case "listShared":
				params = append(params, gin.H{"name": "path", "in": "query", "schema": gin.H{"type": "string"}}, gin.H{"name": "offset", "in": "query", "schema": gin.H{"type": "integer", "minimum": 0}})
			case "readSharedText", "writeSharedText", "downloadShared", "uploadShared":
				params = append(params, gin.H{"name": "path", "in": "query", "required": true, "schema": gin.H{"type": "string"}})
				if ep.operation == "uploadShared" {
					params = append(params, gin.H{"name": "create_only", "in": "query", "schema": gin.H{"type": "boolean"}})
				}
			}
		}
		if ep.path == "/insights" {
			params = append(params, gin.H{"name": "window", "in": "query", "schema": gin.H{"type": "string", "enum": []string{"today", "1h", "24h"}}}, gin.H{"name": "utc_offset", "in": "query", "schema": gin.H{"type": "integer", "minimum": -720, "maximum": 840}})
		}
		if ep.path == "/identities/{hash}/text" {
			op["description"] = "Open an existing UTF-8 file up to 1 MiB. PUT atomically replaces the whole file. The last save wins."
			perms := []string{authcontract.Monitor, authcontract.Read}
			if ep.method == "put" {
				perms = append(perms, authcontract.Write)
			}
			op["x-permissions-all"] = perms
			params = append(params, gin.H{"name": "path", "in": "query", "required": true, "schema": gin.H{"type": "string", "minLength": 1, "maxLength": 4096}})
		}
		if ep.path == "/identities/{hash}/transfers" {
			op["description"] = "Sign one GET or create-only PUT on the owning node. PUT also requires files.write. Stream directly to the URL without credentials."
			op["x-permissions-all"] = []string{authcontract.Monitor, authcontract.Read}
		}
		if ep.path == "/identities/{hash}/files" && ep.method == "post" {
			op["description"] = "Create, mkdir, copy, move, rename or delete. Up to 100 entries from one folder. Check each result. Use transfers for file data."
			op["x-permissions-all"] = []string{authcontract.Monitor, authcontract.Read, authcontract.Write}
		} else if ep.path == "/identities/{hash}/files" {
			op["x-permissions-all"] = []string{authcontract.Monitor, authcontract.Read}
			op["description"] = "Requires monitor.read and files.read within the workspace group and namespace. Returns one page of metadata without file contents."
			params = append(params, gin.H{"name": "path", "in": "query", "description": "Relative directory, requires files.read and monitor.read.", "schema": gin.H{"type": "string"}}, gin.H{"name": "offset", "in": "query", "schema": gin.H{"type": "integer", "minimum": 0}})
		}
		if ep.path == "/identities" {
			params = append(params,
				gin.H{"name": "limit", "in": "query", "schema": gin.H{"type": "integer", "minimum": 1, "maximum": 500, "default": 100}},
				gin.H{"name": "after", "in": "query", "schema": gin.H{"type": "string", "pattern": "^[0-9a-f]{64}$"}},
			)
		}
		if ep.path == "/session" && ep.method != "get" {
			params = append(params, gin.H{"name": "Origin", "in": "header", "required": true, "schema": gin.H{"type": "string", "format": "uri"}, "description": "Same-origin HTTPS Admin origin"})
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if paths[ep.path] == nil {
			paths[ep.path] = gin.H{}
		}
		paths[ep.path][ep.method] = op
	}
	return json.Marshal(gin.H{
		"openapi": "3.1.0",
		"info": gin.H{
			"title":       "Runbox Management API",
			"version":     version,
			"description": "Single-port (:8099) or optional dedicated management listener. Cookie-authenticated changes require same-origin Admin origin and CSRF header.",
		},
		"servers":    []gin.H{{"url": "/admin/v1"}},
		"paths":      paths,
		"components": gin.H{"schemas": schemas, "securitySchemes": schemes},
	})
}
