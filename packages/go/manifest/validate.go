package manifest

import (
	"fmt"
	"regexp"
)

var urlSafeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// materialName is a plain file name: it becomes a URL segment and a path
// component, so separators, leading dots and spaces are out.
var materialName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidMaterialName reports whether name may name a material file.
func ValidMaterialName(name string) bool {
	return materialName.MatchString(name)
}

// materialIssues checks one materials list for bad and repeated names.
func materialIssues(names []string) []string {
	var out []string
	seen := map[string]struct{}{}
	for _, name := range names {
		if !ValidMaterialName(name) {
			out = append(out, fmt.Sprintf("materials: %q is not a plain file name", name))
			continue
		}
		if _, ok := seen[name]; ok {
			out = append(out, fmt.Sprintf("materials: %q is listed twice", name))
		}
		seen[name] = struct{}{}
	}
	return out
}
