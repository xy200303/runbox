package docker

import "strings"

// ResolveSandboxImage expands shorthand tier names ("full", "toolbox", "minimal")
// relative to defaultImage, or returns custom image references verbatim.
func ResolveSandboxImage(specImage, defaultImage string) string {
	raw := strings.TrimSpace(specImage)
	if raw == "" || raw == "default" {
		return defaultImage
	}
	baseRepo, baseTag := splitRepoTag(defaultImage)
	baseTag = strings.TrimSuffix(strings.TrimSuffix(baseTag, "-minimal"), "-toolbox")
	switch raw {
	case "full":
		return baseRepo + ":" + baseTag
	case "toolbox":
		return baseRepo + ":" + baseTag + "-toolbox"
	case "minimal":
		return baseRepo + ":" + baseTag + "-minimal"
	default:
		return raw
	}
}
