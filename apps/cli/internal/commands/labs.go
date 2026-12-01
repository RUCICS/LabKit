package commands

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"labkit.local/apps/cli/internal/ui"

	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"
)

func NewLabsCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	return &cobra.Command{
		Use:   "labs",
		Short: "List labs and their problems",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLabs(cmd.Context(), deps)
		},
	}
}

func runLabs(ctx context.Context, deps *Dependencies) error {
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}
	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	var labs []labView
	if err := withLineSpinner(deps, "Loading labs…", func() error {
		var fetchErr error
		labs, fetchErr = client.listLabs(ctx)
		return fetchErr
	}); err != nil {
		return err
	}
	return renderLabs(deps.Out, deps.BinaryName, labs)
}

// formatDeadline renders a schedule time in the user's local zone.
func formatDeadline(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func renderPhase(theme ui.Theme, phase string) string {
	switch phase {
	case "open":
		return theme.SuccessStyle.Render(phase)
	case "upcoming":
		return theme.WarningStyle.Render(phase)
	default:
		return theme.MutedStyle.Render(phase)
	}
}

func renderLabs(out io.Writer, binaryName string, labs []labView) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	if _, err := fmt.Fprintln(out, theme.TitleStyle.Render("Labs")+theme.MutedStyle.Render(fmt.Sprintf(" · %d", len(labs)))); err != nil {
		return err
	}
	if len(labs) == 0 {
		_, err := fmt.Fprintln(out, "\n  "+theme.MutedStyle.Render("No labs are visible yet."))
		return err
	}
	const gap = "  "
	for _, lab := range labs {
		idW, nameW := 0, 0
		for _, problem := range lab.Problems {
			idW = max(idW, len(problem.ID))
			nameW = max(nameW, runewidth.StringWidth(problem.Name))
		}
		header := theme.TitleStyle.Render(lab.Name) + "  " + theme.ValueStyle.Render(lab.ID) +
			theme.MutedStyle.Render(" · ") + renderPhase(theme, lab.Phase) +
			theme.MutedStyle.Render(" · closes "+formatDeadline(lab.Schedule.Close))
		if _, err := fmt.Fprintln(out, "\n  "+header); err != nil {
			return err
		}
		for _, problem := range lab.Problems {
			row := ui.PadRight(theme.ValueStyle.Render(problem.ID), idW) + gap +
				ui.PadRight(problem.Name, nameW) + gap +
				ui.PadRight(renderPhase(theme, problem.Phase), len("upcoming")) + gap +
				theme.MutedStyle.Render("closes "+formatDeadline(problem.Schedule.Close))
			if _, err := fmt.Fprintln(out, "    "+row); err != nil {
				return err
			}
		}
	}
	hint := fmt.Sprintf("Use a problem with %s board <problem> or --lab <lab>/<problem>.", displayCommandName(binaryName))
	_, err := fmt.Fprintln(out, "\n  "+theme.MutedStyle.Render(hint))
	return err
}

// renderLabOverview shows each problem of a lab with the viewer's standing.
// Standing columns are blank when the lab was fetched without a signature.
func renderLabOverview(out io.Writer, binaryName string, lab labView) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	labName := strings.TrimSpace(lab.Name)
	if labName == "" {
		labName = lab.ID
	}
	heading := theme.TitleStyle.Render(labName) + theme.MutedStyle.Render(" · ") + renderPhase(theme, lab.Phase) +
		theme.MutedStyle.Render(fmt.Sprintf(" · %d problems", len(lab.Problems)))
	if _, err := fmt.Fprintln(out, heading+"\n"); err != nil {
		return err
	}

	standings := map[string]problemStanding{}
	if lab.Viewer != nil {
		for _, standing := range lab.Viewer.Problems {
			standings[standing.ProblemID] = standing
		}
	}

	const (
		phaseW = 8
		rankW  = 7
		scoreW = 9
		gap    = "  "
	)
	idW, nameW := len("PROBLEM"), len("NAME")
	for i, problem := range lab.Problems {
		idW = max(idW, len(problem.ID))
		nameW = max(nameW, runewidth.StringWidth(overviewProblemName(i, problem)))
	}
	header := ui.PadRight(theme.MutedStyle.Render("PROBLEM"), idW) + gap +
		ui.PadRight(theme.MutedStyle.Render("NAME"), nameW) + gap +
		ui.PadRight(theme.MutedStyle.Render("PHASE"), phaseW) + gap +
		ui.PadRight(theme.MutedStyle.Render("RANK"), rankW) + gap +
		ui.PadRight(theme.MutedStyle.Render("SCORE"), scoreW) + gap +
		theme.MutedStyle.Render("TODAY")
	if _, err := fmt.Fprintln(out, "  "+header); err != nil {
		return err
	}
	rowWidth := idW + nameW + phaseW + rankW + scoreW + len("TODAY") + 5*len(gap)
	if _, err := fmt.Fprintln(out, "  "+theme.SeparatorStyle.Render(strings.Repeat("─", rowWidth))); err != nil {
		return err
	}

	for i, problem := range lab.Problems {
		rank, score, today := "—", "—", "—"
		if standing, ok := standings[problem.ID]; ok {
			if standing.Rank > 0 {
				rank = fmt.Sprintf("%d/%d", standing.Rank, standing.Ranked)
			} else {
				rank = fmt.Sprintf("—/%d", standing.Ranked)
			}
			if standing.Score != nil {
				score = formatScore(standing.Score.Value, metricUnit(problem, standing.Score.MetricID))
			}
			if standing.Quota != nil {
				today = fmt.Sprintf("%d/%d left", standing.Quota.Left, standing.Quota.Daily)
			}
		}
		row := ui.PadRight(theme.ValueStyle.Render(problem.ID), idW) + gap +
			ui.PadRight(overviewProblemName(i, problem), nameW) + gap +
			ui.PadRight(renderPhase(theme, problem.Phase), phaseW) + gap +
			ui.PadRight(rank, rankW) + gap +
			ui.PadRight(score, scoreW) + gap +
			theme.MutedStyle.Render(today)
		if _, err := fmt.Fprintln(out, "  "+row); err != nil {
			return err
		}
	}

	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if lab.Viewer == nil {
		if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render(fmt.Sprintf("Run %s auth to see your rank and quota.", displayCommandName(binaryName)))); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render(fmt.Sprintf("Run %s board <problem> for a problem's leaderboard.", displayCommandName(binaryName))))
	return err
}

func overviewProblemName(index int, problem problemView) string {
	return strings.TrimSpace(fmt.Sprintf("P%d %s", index+1, problem.Name))
}

func metricUnit(problem problemView, metricID string) string {
	for _, metric := range problem.Metrics {
		if metric.ID == metricID {
			return metric.Unit
		}
	}
	return ""
}
