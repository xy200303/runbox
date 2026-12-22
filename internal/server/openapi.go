package server

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/jsonschema-go/jsonschema"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/sdk/go"
)

// Build the management contract once per listener. Runtime data, actual token
// values, configured addresses and workspace identifiers are never included.
func (s *Server) adminSpecification() gin.HandlerFunc {
	document := sync.OnceValues(func() ([]byte, error) {
		return adminOpenAPI(s.cfg.Version, s.controller != nil, s.cfg.ConsoleEnabled)
	})
	return func(c *gin.Context) {
		data, err := document()
		if err != nil {
			s.fail(c, err)
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	}
}

type adminEndpoint struct {
	method, path, operation, permission, input, output string
}

func managementEndpoints(cluster, console bool) []adminEndpoint {
	events := auth.Monitor
	if cluster {
		events += "|" + auth.NodesRead
	}
	routes := []adminEndpoint{
		{"get", "/openapi.json", "getAdminSpecification", "", "", "OpenAPI"},
		{"get", "/overview", "getOverview", auth.Monitor, "", "Overview"},
		{"get", "/events", "watchEvents", events, "", "Stream"},
		{"get", "/namespaces", "listNamespaces", auth.Monitor, "", "Namespaces"},
		{"get", "/identities", "listIdentities", auth.Monitor, "", "IdentityPage"},
		{"get", "/tasks", "listTasks", auth.Monitor, "", "Tasks"},
		{"post", "/tasks/{id}/stop", "stopTask", auth.StopTasks, "", "Task"},
		{"get", "/tokens", "listTokens", auth.TokensRead, "", "Tokens"},
		{"post", "/tokens", "createToken", auth.TokensWrite, "TokenGrant", "IssuedToken"},
		{"post", "/tokens/{id}/rotate", "rotateToken", auth.TokensWrite, "", "IssuedToken"},
		{"delete", "/tokens/{id}", "revokeToken", auth.TokensWrite, "", ""},
		{"get", "/audit", "listAudit", auth.AuditRead, "", "Audit"},
		{"post", "/settings/preview", "previewCleanup", auth.SettingsRead, "CleanupRequest", "CleanupPreview"},
		{"get", "/settings", "getSettings", auth.SettingsRead, "", "Settings"},
		{"patch", "/settings", "updateSettings", auth.Settings, "SettingsPatch", "Settings"},
	}
	for _, scope := range []struct{ path, name string }{
		{"/policies/default", "Default"}, {"/namespaces/{namespace}/policy", "Namespace"}, {"/identities/{hash}/policy", "Identity"},
	} {
		routes = append(routes,
			adminEndpoint{"get", scope.path, "get" + scope.name + "Policy", auth.Monitor + "|" + auth.Policies, "", "ResourcePolicy"},
			adminEndpoint{"patch", scope.path, "update" + scope.name + "Policy", auth.Policies, "PolicyPatch", "ResourcePolicy"})
	}
	if cluster {
		routes = append(routes,
			adminEndpoint{"get", "/cluster/join", "getJoin", auth.NodesRead, "", "JoinConfig"},
			adminEndpoint{"patch", "/cluster/join", "updateJoin", auth.JoinConfigure, "JoinUpdate", "JoinConfig"},
			adminEndpoint{"post", "/cluster/join/reveal", "revealJoin", auth.JoinReveal, "", "JoinSecret"},
			adminEndpoint{"post", "/cluster/join/rotate", "rotateJoin", auth.JoinRotate, "", "JoinConfig"},
			adminEndpoint{"get", "/nodes", "listNodes", auth.NodesRead, "", "Nodes"},
			adminEndpoint{"post", "/nodes/{id}/approve", "approveNode", auth.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/drain", "drainNode", auth.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/resume", "resumeNode", auth.NodesWrite, "", ""},
			adminEndpoint{"post", "/nodes/{id}/relocate", "relocateNode", auth.NodesWrite, "Relocation", "RestoreGrant"},
			adminEndpoint{"delete", "/nodes/{id}", "removeNode", auth.NodesWrite, "", ""})
	}
	if console {
		routes = append(routes,
			adminEndpoint{"get", "/session", "currentSession", "", "", "ConsoleSession"},
			adminEndpoint{"post", "/session", "login", "", "", "ConsoleSession"},
			adminEndpoint{"delete", "/session", "logout", "", "", ""})
	}
	return routes
}

type consoleSessionView struct {
	Role           string     `json:"role"`
	Version        string     `json:"version"`
	GrantExpiresAt *time.Time `json:"grant_expires_at"`
	TokenID        string     `json:"token_id"`
	Permissions    []string   `json:"permissions"`
	Namespaces     []string   `json:"namespaces"`
	CSRFToken      string     `json:"csrf_token"`
	ExpiresAt      time.Time  `json:"expires_at"`
}

func adminSchemas(cluster, console bool) (gin.H, error) {
	types := gin.H{
		"CleanupRequest": cleanupRequest{}, "CleanupPreview": sandbox.CleanupPreview{},
		"Error": sandbox.Error{}, "Settings": sandbox.Settings{}, "TokenGrant": sandbox.TokenGrant{},
		"IssuedToken": sandbox.IssuedToken{}, "ResourcePolicy": sandbox.ResourcePolicy{},
		"Overview": sandbox.Overview{}, "IdentityPage": sandbox.IdentityPage{}, "Task": sandbox.TaskInfo{},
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
	if console {
		types["ConsoleSession"] = consoleSessionView{}
	}
	if cluster {
		types["Relocation"] = sandbox.Relocation{}
		types["RestoreGrant"] = sandbox.RestoreGrant{}
		types["JoinConfig"] = sandbox.JoinConfig{}
		types["JoinSecret"] = sandbox.JoinSecret{}
		types["JoinUpdate"] = sandbox.JoinUpdate{}
		types["Nodes"] = struct {
			Nodes []sandbox.NodeStatus `json:"nodes"`
		}{}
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
		return gin.H{"type": "object", "additionalProperties": false, "minProperties": 1, "properties": props,
			"description": "Only included fields change. Use null to inherit the parent value."}
	}
	schemas["SettingsPatch"] = patch(map[string]int64{"retention_seconds": 9223372036, "sweep_interval_seconds": 9223372036, "max_concurrency": 4096, "max_identity_concurrency": 4096, "max_queue": 4096, "min_free_bytes": 1<<63 - 1, "min_free_inodes": 1<<63 - 1})
	schemas["PolicyPatch"] = patch(map[string]int64{
		"max_identity_concurrency": 4096, "max_timeout_seconds": 9223372036, "max_stdout_bytes": 1<<31 - 1,
		"max_upload_bytes": 1<<53 - 1, "memory_high_bytes": 1<<53 - 1, "memory_max_bytes": 1<<53 - 1,
		"memory_swap_max_bytes": 1<<53 - 1, "cpu_millis": 1<<31 - 1, "cpu_weight": 10000, "pids_max": 1<<31 - 1,
		"max_session_idle_seconds": 9223372036, "max_session_lifetime_seconds": 9223372036, "network_mode": 3, "network_ingress_bytes_per_second": 10_000_000_000, "network_egress_bytes_per_second": 10_000_000_000,
	})
	return schemas, nil
}

func adminOpenAPI(version string, cluster, console bool) ([]byte, error) {
	if version == "" {
		version = sandbox.Version
	}
	schemas, err := adminSchemas(cluster, console)
	if err != nil {
		return nil, err
	}
	schemes := gin.H{"ManagementToken": gin.H{"type": "http", "scheme": "bearer"}}
	if console {
		schemes["ConsoleCookie"] = gin.H{"type": "apiKey", "in": "cookie", "name": sessionCookie}
		schemes["CSRF"] = gin.H{"type": "apiKey", "in": "header", "name": "X-CSRF-Token"}
	}
	media := func(model string) gin.H {
		return gin.H{"application/json": gin.H{"schema": gin.H{"$ref": "#/components/schemas/" + model}}}
	}
	paths := map[string]gin.H{}
	for _, ep := range managementEndpoints(cluster, console) {
		security := []gin.H{{"ManagementToken": []string{}}}
		if console && ep.operation != "login" {
			cookie := gin.H{"ConsoleCookie": []string{}}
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
			if ep.operation == "createToken" {
				status = "201"
			}
		}
		responses := gin.H{status: res, "default": gin.H{"description": "Runbox API error", "content": media("Error")}}
		op := gin.H{"operationId": ep.operation, "security": security, "responses": responses, "tags": []string{strings.Split(ep.path, "/")[1]}}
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
		case "/overview", "/tasks", "/namespaces", "/identities", "/events":
			params = append(params, gin.H{"name": "namespace", "in": "query", "allowEmptyValue": true, "schema": gin.H{"type": "string"}, "description": "Omit for all permitted namespaces. Empty selects unscoped identities."})
		}
		if ep.path == "/identities" {
			params = append(params, gin.H{"name": "limit", "in": "query", "schema": gin.H{"type": "integer", "minimum": 1, "maximum": 500, "default": 100}},
				gin.H{"name": "after", "in": "query", "schema": gin.H{"type": "string", "pattern": "^[0-9a-f]{64}$"}})
		}
		if ep.path == "/session" && ep.method != "get" {
			params = append(params, gin.H{"name": "Origin", "in": "header", "required": true, "schema": gin.H{"type": "string", "format": "uri"}, "description": "Same-origin HTTPS console origin"})
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if paths[ep.path] == nil {
			paths[ep.path] = gin.H{}
		}
		paths[ep.path][ep.method] = op
	}
	return json.Marshal(gin.H{"openapi": "3.1.0", "info": gin.H{"title": "Runbox Management API", "version": version,
		"description": "Use the separate management listener. Cookie-authenticated changes require the HTTPS console origin and CSRF header."},
		"servers": []gin.H{{"url": "/admin/v1"}}, "paths": paths, "components": gin.H{"schemas": schemas, "securitySchemes": schemes}})
}
