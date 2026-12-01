package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"labkit.local/apps/cli/internal/config"
)

// labTarget is the lab a command acts on, plus what the invocation says about
// the problem before the lab's problem list is known.
type labTarget struct {
	LabID string
	// FlagProblem is the problem from --lab <lab>/<problem>.
	FlagProblem string
	// project is the material-pack config, set only when it belongs to LabID:
	// its problem directories mean nothing for another lab.
	project     *config.ProjectConfig
	projectRoot string
	// cwdProblem is the mapped problem whose directory contains the working
	// directory.
	cwdProblem string
}

// parseLabFlag splits --lab into a lab id and an optional problem id.
func parseLabFlag(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", nil
	}
	lab, problem, hasProblem := strings.Cut(raw, "/")
	if lab == "" || hasProblem && (problem == "" || strings.Contains(problem, "/")) {
		return "", "", fmt.Errorf("invalid --lab %q: want <lab> or <lab>/<problem>", raw)
	}
	return lab, problem, nil
}

// resolveLabTarget determines the lab from --lab, else the project or legacy
// config (already merged into cfg.Lab by resolveConfig).
func resolveLabTarget(deps *Dependencies, cfg config.Config) (labTarget, error) {
	flagLab, flagProblem, err := parseLabFlag(deps.Lab)
	if err != nil {
		return labTarget{}, err
	}
	labID := flagLab
	if labID == "" {
		labID = strings.TrimSpace(cfg.Lab)
	}
	if labID == "" {
		return labTarget{}, fmt.Errorf("lab id is required; pass --lab or set lab in .labkit/config.toml")
	}
	target := labTarget{LabID: labID, FlagProblem: flagProblem}

	local, root, err := config.FindLocalConfig("")
	if err != nil {
		return labTarget{}, err
	}
	if root == "" || strings.TrimSpace(local.Lab) != labID {
		return target, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return labTarget{}, err
	}
	target.project = &local
	target.projectRoot = root
	target.cwdProblem = local.ProblemContaining(root, wd)
	return target, nil
}

// resolveProblem picks the problem by priority: --lab <lab>/<problem>, then a
// problem named on the command line, then the mapped directory containing the
// working directory. It returns nil when none of them names a problem. A named
// problem the lab does not have is an error.
func (t labTarget) resolveProblem(lab labView, argProblem string) (*problemView, error) {
	id := t.FlagProblem
	if argProblem != "" {
		if id != "" && id != argProblem {
			return nil, fmt.Errorf("--lab names problem %q but the command names %q; give only one", id, argProblem)
		}
		id = argProblem
	}
	fromCwd := false
	if id == "" && t.cwdProblem != "" {
		id, fromCwd = t.cwdProblem, true
	}
	if id == "" {
		return nil, nil
	}
	problem := lab.problem(id)
	if problem == nil {
		if fromCwd {
			return nil, fmt.Errorf(".labkit/config.toml maps the current directory to problem %q, but lab %s has no such problem; %s",
				id, lab.ID, problemChoices(lab))
		}
		return nil, fmt.Errorf("lab %s has no problem %q; %s", lab.ID, id, problemChoices(lab))
	}
	return problem, nil
}

// requireProblem is resolveProblem for commands that cannot act on the whole
// lab.
func (t labTarget) requireProblem(lab labView, argProblem, binaryName, command string) (*problemView, error) {
	problem, err := t.resolveProblem(lab, argProblem)
	if err != nil {
		return nil, err
	}
	if problem == nil {
		return nil, t.missingProblemError(lab, binaryName, command)
	}
	return problem, nil
}

func (t labTarget) missingProblemError(lab labView, binaryName, command string) error {
	return fmt.Errorf("no problem selected for lab %s; run `%s %s <problem>` or pass --lab %s/<problem>; %s",
		lab.ID, displayCommandName(binaryName), command, lab.ID, problemChoices(lab))
}

func problemChoices(lab labView) string {
	if len(lab.Problems) == 0 {
		return "the lab has no problems"
	}
	ids := make([]string, 0, len(lab.Problems))
	for _, problem := range lab.Problems {
		ids = append(ids, problem.ID)
	}
	return "problems: " + strings.Join(ids, ", ")
}

// collectProblemFiles finds the problem's submission files in its mapped
// directory, for a submit that names no files.
func (t labTarget) collectProblemFiles(problem problemView, binaryName string) ([]string, error) {
	if len(problem.Submit.Files) == 0 {
		return nil, fmt.Errorf("manifest does not declare submission files")
	}
	if t.project == nil {
		return nil, fmt.Errorf("no files given and no .labkit/config.toml for lab %s maps problem %s to a directory; pass the files: %s submit %s %s",
			t.LabID, problem.ID, displayCommandName(binaryName), problem.ID, strings.Join(problem.Submit.Files, " "))
	}
	dir, ok := t.project.ProblemDir(t.projectRoot, problem.ID)
	if !ok {
		return nil, fmt.Errorf("no files given and .labkit/config.toml has no [problems.%s] dir; add one or pass the files: %s submit %s %s",
			problem.ID, displayCommandName(binaryName), problem.ID, strings.Join(problem.Submit.Files, " "))
	}
	shownDir := t.project.Problems[problem.ID].Dir
	paths := make([]string, 0, len(problem.Submit.Files))
	missing := make([]string, 0)
	for _, name := range problem.Submit.Files {
		path := filepath.Join(dir, name)
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, name)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s in %s is not a regular file", name, shownDir)
		}
		paths = append(paths, path)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("problem %s submits %s, but %s missing from %s",
			problem.ID, strings.Join(problem.Submit.Files, ", "), strings.Join(missing, ", ")+pluralVerb(len(missing)), shownDir)
	}
	return paths, nil
}

func pluralVerb(n int) string {
	if n == 1 {
		return " is"
	}
	return " are"
}
