package engine

import "strings"

// Folders that apps of the Home OS family keep for themselves and that must not be archived with them:
// their own backups of other apps (already backed up on their own) and caches that are downloaded again.
// Always applied on top of the per-app excludes; the app settings sheet lists them.
var builtinExcludes = []struct {
	name     string   // container name, or the image repository's last part
	patterns []string // same syntax as the per-app excludes
}{
	// AppManager Pro: app-backups/ holds its copies of other apps' AppData (hundreds of MB), trivy/ the
	// scanner binary and its vulnerability database.
	{"appmanager-pro", []string{"app-backups", "trivy"}},
}

// BuiltinExcludes returns the built-in excludes for a container (by name or image).
func BuiltinExcludes(name, image string) []string {
	repo := image
	if i := strings.LastIndex(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	if i := strings.Index(repo, ":"); i >= 0 {
		repo = repo[:i]
	}
	for _, b := range builtinExcludes {
		if strings.EqualFold(name, b.name) || strings.EqualFold(repo, b.name) {
			return append([]string(nil), b.patterns...)
		}
	}
	return nil
}

// excludesFor joins the built-in and the per-app excludes.
func excludesFor(name, image string, own []string) []string {
	return append(BuiltinExcludes(name, image), own...)
}
