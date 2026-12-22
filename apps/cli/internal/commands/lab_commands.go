package commands

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"labkit.local/apps/cli/internal/config"
	"labkit.local/apps/cli/internal/ui"
	"labkit.local/packages/go/auth"
	"labkit.local/packages/go/manifest"

	"github.com/spf13/cobra"
)

// labView mirrors the server's lab JSON (GET /api/labs, GET /api/labs/{lab}).
// Problems are listed in authored order. Viewer is present only on a signed
// lab detail request.
type labView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Schedule    labSchedule   `json:"schedule"`
	Phase       string        `json:"phase"`
	Problems    []problemView `json:"problems"`
	Viewer      *labViewer    `json:"viewer,omitempty"`
}

type labSchedule struct {
	Visible time.Time `json:"visible"`
	Open    time.Time `json:"open"`
	Close   time.Time `json:"close"`
}

// problemView mirrors one problem of a lab view. Schedule is the effective
// window, already merged with the lab's.
type problemView struct {
	ID          string                   `json:"id"`
	Name        string                   `json:"name"`
	Description string                   `json:"description"`
	Submit      manifest.SubmitSection   `json:"submit"`
	Quota       manifest.QuotaSection    `json:"quota"`
	Metrics     []manifest.MetricSection `json:"metrics"`
	Board       manifest.BoardSection    `json:"board"`
	Schedule    problemWindow            `json:"schedule"`
	Phase       string                   `json:"phase"`
}

type problemWindow struct {
	Open  time.Time `json:"open"`
	Close time.Time `json:"close"`
	// LateClose is zero when no late submissions are accepted.
	LateClose time.Time `json:"late_close,omitzero"`
}

type labViewer struct {
	Problems []problemStanding `json:"problems"`
}

// problemStanding is the signed-in viewer's position on one problem.
type problemStanding struct {
	ProblemID string                `json:"problem_id"`
	Rank      int                   `json:"rank,omitempty"`
	Ranked    int                   `json:"ranked"`
	Score     *boardScoreResponse   `json:"score,omitempty"`
	Quota     *quotaSummaryResponse `json:"quota,omitempty"`
}

type labListResponse struct {
	Labs []labView `json:"labs"`
}

// problem returns the lab's problem with the given id, or nil.
func (l labView) problem(id string) *problemView {
	for i := range l.Problems {
		if l.Problems[i].ID == id {
			return &l.Problems[i]
		}
	}
	return nil
}

// problemTitle renders "PerfLab / p1 边缘检测": problems are labelled by
// their id, the name commands take and the web UI shows.
func (l labView) problemTitle(p problemView) string {
	labName := strings.TrimSpace(l.Name)
	if labName == "" {
		labName = l.ID
	}
	label := p.ID
	if name := strings.TrimSpace(p.Name); name != "" {
		label += " " + name
	}
	return labName + " / " + label
}

type boardResponse struct {
	LabID          string                `json:"lab_id"`
	ProblemID      string                `json:"problem_id"`
	SelectedMetric string                `json:"selected_metric"`
	RankAll        bool                  `json:"rank_all"`
	Metrics        []boardMetricResponse `json:"metrics"`
	Rows           []boardRowResponse    `json:"rows"`
	Quota          *quotaSummaryResponse `json:"quota,omitempty"`
}

type boardMetricResponse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Sort     string `json:"sort"`
	Selected bool   `json:"selected,omitempty"`
}

type boardRowResponse struct {
	Rank        int                  `json:"rank"`
	Nickname    string               `json:"nickname"`
	Track       string               `json:"track,omitempty"`
	Scores      []boardScoreResponse `json:"scores"`
	UpdatedAt   time.Time            `json:"updated_at"`
	CurrentUser bool                 `json:"current_user,omitempty"`
}

type boardScoreResponse struct {
	MetricID string  `json:"metric_id"`
	Value    float32 `json:"value"`
}

type historyResponse struct {
	Submissions []historyItemResponse `json:"submissions"`
	Quota       *quotaSummaryResponse `json:"quota,omitempty"`
}

type historyItemResponse struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	Late       bool       `json:"late,omitempty"`
	Verdict    string     `json:"verdict,omitempty"`
	Message    string     `json:"message,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// profileResponse is the part of the account profile the CLI shows.
type profileResponse struct {
	Nickname string `json:"nickname"`
}

// trackResponse is the user's chosen track on one problem.
type trackResponse struct {
	LabID     string `json:"lab_id"`
	ProblemID string `json:"problem_id"`
	Track     string `json:"track,omitempty"`
	Pick      bool   `json:"pick"`
}

type submissionResponse struct {
	ID          string                `json:"id"`
	Status      string                `json:"status"`
	ArtifactKey string                `json:"artifact_key,omitempty"`
	ContentHash string                `json:"content_hash,omitempty"`
	Late        bool                  `json:"late,omitempty"`
	Quota       *quotaSummaryResponse `json:"quota,omitempty"`
}

type submissionDetailResponse struct {
	ID         string                `json:"id"`
	Status     string                `json:"status"`
	Verdict    string                `json:"verdict,omitempty"`
	Message    string                `json:"message,omitempty"`
	QuotaState string                `json:"quota_state,omitempty"`
	Detail     json.RawMessage       `json:"detail,omitempty"`
	Scores     []submissionScoreItem `json:"scores,omitempty"`
	CreatedAt  time.Time             `json:"created_at"`
	FinishedAt *time.Time            `json:"finished_at,omitempty"`
	Quota      *quotaSummaryResponse `json:"quota,omitempty"`
	Progress   *submissionProgress   `json:"progress,omitempty"`
}

type submissionScoreItem struct {
	MetricID string  `json:"metric_id"`
	Value    float64 `json:"value"`
}

type quotaSummaryResponse struct {
	Daily     int                   `json:"daily"`
	Used      int                   `json:"used"`
	Left      int                   `json:"left"`
	ResetHint string                `json:"reset_hint"`
	Bonus     *bonusSummaryResponse `json:"bonus,omitempty"`
}

type bonusSummaryResponse struct {
	Remaining int `json:"remaining"`
}

type latestSubmissionHintResponse struct {
	ContentHash string    `json:"content_hash"`
	CreatedAt   time.Time `json:"created_at"`
}

type submitPrecheckResponse struct {
	Quota            *quotaSummaryResponse         `json:"quota,omitempty"`
	LatestSubmission *latestSubmissionHintResponse `json:"latest_submission,omitempty"`
}

var submitInterruptContext = func(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt)
}

type submissionFile struct {
	Name    string
	Path    string
	Content []byte
}

func NewSubmitCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	var detach bool
	var noWait bool
	cmd := &cobra.Command{
		Use:   "submit [problem] [files...]",
		Short: "Submit files for a problem",
		Long: "Submit files for a problem. Without files, the problem's submission files are\n" +
			"collected from its directory as mapped in .labkit/config.toml.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSubmit(cmd.Context(), deps, args, detach, noWait)
		},
	}
	cmd.Flags().BoolVar(&detach, "detach", false, "Submit and exit without waiting for the result")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Submit and exit without waiting for the result")
	return cmd
}

func NewBoardCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	var by string
	cmd := &cobra.Command{
		Use:   "board [problem]",
		Short: "Show a problem's leaderboard, or the lab overview",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBoard(cmd.Context(), deps, args, by)
		},
	}
	cmd.Flags().StringVar(&by, "by", "", "Select a metric to rank by")
	return cmd
}

func NewHistoryCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	return &cobra.Command{
		Use:   "history [problem] [submission-id]",
		Short: "Show submission history",
		Args:  cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHistory(cmd.Context(), deps, args)
		},
	}
}

func NewNickCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	return &cobra.Command{
		Use:   "nick <name>",
		Short: "Update your nickname",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runNick(cmd.Context(), deps, args[0])
		},
	}
}

func NewTrackCommand(deps *Dependencies) *cobra.Command {
	deps = normalizeDependencies(deps)
	return &cobra.Command{
		Use:   "track [problem] <metric_id>",
		Short: "Update your track",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrack(cmd.Context(), deps, args)
		},
	}
}

func runSubmit(ctx context.Context, deps *Dependencies, args []string, detach, noWait bool) error {
	cfg, err := resolveConfig(deps)
	if err != nil {
		return err
	}
	target, err := resolveLabTarget(deps, cfg)
	if err != nil {
		return err
	}
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}

	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	lab, err := client.getLab(ctx, target.LabID)
	if err != nil {
		return err
	}
	argProblem, paths := "", args
	if len(args) > 0 && lab.problem(args[0]) != nil {
		argProblem, paths = args[0], args[1:]
	}
	problem, err := target.requireProblem(lab, argProblem, deps.BinaryName, "submit")
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		paths, err = target.collectProblemFiles(*problem, deps.BinaryName)
		if err != nil {
			return err
		}
	}
	files, err := validateSubmissionFiles(problem.Submit.Files, paths)
	if err != nil {
		return err
	}
	if err := renderSubmissionTaskStart(deps.Out, lab.ID+"/"+problem.ID); err != nil {
		return err
	}
	var live *submitLiveRenderer
	if submitOutputIsTTY(deps.Out) {
		live = newSubmitLiveRenderer(deps.Out, deps.Now, client.now().UTC(), "submitting")
		if err := live.Start(); err != nil {
			return err
		}
	}
	archiveHash, err := submissionArchiveHash(files)
	if err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}
	if cfg.KeyID == 0 {
		if live != nil {
			_ = live.Stop()
		}
		return fmt.Errorf("key id is required; run auth first")
	}
	privateKey, err := readPrivateKeyWithDeps(deps, cfg.KeyPath)
	if err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}
	precheck, err := client.getSubmitPrecheck(ctx, lab.ID, problem.ID, cfg, privateKey)
	if err != nil {
		if warningErr := renderSubmitPrecheckUnavailable(deps.Out); warningErr != nil {
			if live != nil {
				_ = live.Stop()
			}
			return warningErr
		}
	} else {
		latestDuplicate := duplicateLatestSubmission(precheck, archiveHash)
		if latestDuplicate != nil {
			continueSubmit, err := confirmDuplicateSubmission(deps, live, latestDuplicate)
			if err != nil {
				if live != nil {
					_ = live.Stop()
				}
				return err
			}
			if !continueSubmit {
				if live != nil {
					if err := live.Stop(); err != nil {
						return err
					}
				}
				return renderSubmissionCancelled(deps.Out)
			}
		}
	}
	body, contentType, err := buildMultipartSubmission(files)
	if err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}
	nonce, err := newNonce()
	if err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}
	payload := auth.NewPayload(lab.ID, client.now().UTC(), nonce, submissionFileNames(files)).
		WithProblem(problem.ID).
		WithContentHash(archiveHash)
	req, err := client.signedRequestWithPayload(ctx, http.MethodPost, problemPath(lab.ID, problem.ID, "/submit"), body, contentType, cfg, privateKey, payload)
	if err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}

	var submission submissionResponse
	if err := client.doJSON(req, &submission); err != nil {
		if live != nil {
			_ = live.Stop()
		}
		return err
	}

	if detach || noWait {
		if live != nil {
			if err := live.Stop(); err != nil {
				return err
			}
		}
		if err := renderSubmissionSummary(deps.Out, submission, "", ""); err != nil {
			return err
		}
		return renderLateNotice(deps.Out, submission)
	}

	waitCtx, stop := submitInterruptContext(ctx)
	defer stop()

	current := submission
	lastStatus := ""
	statusHistory := []string{}
	var detail submissionDetailResponse
	if live != nil {
		if err := live.Update(current.Status); err != nil {
			return err
		}
	}
	for {
		if current.Status != lastStatus {
			statusHistory = appendSubmissionStatus(statusHistory, current.Status)
			if live != nil {
				if err := live.Update(current.Status); err != nil {
					return err
				}
			}
			lastStatus = current.Status
		}
		if submissionIsTerminal(current.Status) {
			if detail.ID != "" && detail.ID == current.ID && strings.EqualFold(detail.Status, current.Status) {
				break
			}
			fetched, err := client.getSubmissionDetail(waitCtx, lab.ID, problem.ID, current.ID, cfg, privateKey)
			if err != nil {
				if live != nil {
					if stopErr := live.Stop(); stopErr != nil {
						return stopErr
					}
				} else if err := renderSubmissionStatusSummary(deps.Out, statusHistory); err != nil {
					return err
				}
				return submitWaitError(deps.Out, current.ID, err)
			}
			detail = fetched
			break
		}

		select {
		case <-waitCtx.Done():
			if live != nil {
				if err := live.Stop(); err != nil {
					return err
				}
			} else if err := renderSubmissionStatusSummary(deps.Out, statusHistory); err != nil {
				return err
			}
			return submitWaitInterrupted(deps.Out, current.ID)
		case <-time.After(deps.PollInterval):
		}

		fetched, err := client.getSubmissionDetail(waitCtx, lab.ID, problem.ID, current.ID, cfg, privateKey)
		if err != nil {
			if live != nil {
				if stopErr := live.Stop(); stopErr != nil {
					return stopErr
				}
			} else if err := renderSubmissionStatusSummary(deps.Out, statusHistory); err != nil {
				return err
			}
			return submitWaitError(deps.Out, current.ID, err)
		}
		current.Status = fetched.Status
		detail = fetched
		if live != nil {
			if err := live.UpdateProgress(fetched.Progress); err != nil {
				return err
			}
		}
	}

	if live != nil {
		if err := live.Stop(); err != nil {
			return err
		}
	} else if err := renderSubmissionStatusSummary(deps.Out, statusHistory); err != nil {
		return err
	}

	if err := renderSubmissionFinal(deps.Out, lab.problemTitle(*problem), problem.Metrics, detail); err != nil {
		return err
	}
	return renderLateNotice(deps.Out, submission)
}

func runBoard(ctx context.Context, deps *Dependencies, args []string, by string) error {
	cfg, err := resolveConfig(deps)
	if err != nil {
		return err
	}
	target, err := resolveLabTarget(deps, cfg)
	if err != nil {
		return err
	}
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}
	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	argProblem := ""
	if len(args) > 0 {
		argProblem = args[0]
	}
	var (
		lab     labView
		problem *problemView
		board   boardResponse
	)
	if err := withLineSpinner(deps, "Loading leaderboard…", func() error {
		var privateKey ed25519.PrivateKey
		if cfg.KeyID != 0 {
			var readErr error
			privateKey, readErr = readPrivateKeyWithDeps(deps, cfg.KeyPath)
			if readErr != nil {
				return readErr
			}
		}
		var fetchErr error
		if privateKey != nil {
			lab, fetchErr = client.getSignedLab(ctx, target.LabID, cfg, privateKey)
			if isUnauthorized(fetchErr) {
				warnSignedBoardUnauthorized(deps)
				privateKey = nil
			}
		}
		if privateKey == nil {
			lab, fetchErr = client.getLab(ctx, target.LabID)
		}
		if fetchErr != nil {
			return fetchErr
		}
		problem, fetchErr = target.resolveProblem(lab, argProblem)
		if fetchErr != nil {
			return fetchErr
		}
		if problem == nil {
			if strings.TrimSpace(by) != "" {
				return target.missingProblemError(lab, deps.BinaryName, "board")
			}
			return nil
		}
		if privateKey != nil {
			board, fetchErr = client.getSignedBoard(ctx, lab.ID, problem.ID, by, cfg, privateKey)
			if !isUnauthorized(fetchErr) {
				return fetchErr
			}
			warnSignedBoardUnauthorized(deps)
		}
		board, fetchErr = client.getBoard(ctx, lab.ID, problem.ID, by)
		return fetchErr
	}); err != nil {
		return err
	}
	if problem == nil {
		return renderLabOverview(deps.Out, deps.BinaryName, lab)
	}
	return renderBoard(deps.Out, deps.BinaryName, lab.problemTitle(*problem), *problem, board)
}

func isUnauthorized(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized
}

func warnSignedBoardUnauthorized(deps *Dependencies) {
	if deps.Err == nil {
		return
	}
	theme := ui.DefaultTheme()
	_, _ = fmt.Fprintln(deps.Err, theme.MutedStyle.Render("Signed leaderboard request was unauthorized; showing public leaderboard. (Check --server-url or rerun auth)"))
}

func runHistory(ctx context.Context, deps *Dependencies, args []string) error {
	cfg, err := resolveConfig(deps)
	if err != nil {
		return err
	}
	target, err := resolveLabTarget(deps, cfg)
	if err != nil {
		return err
	}
	if cfg.KeyID == 0 {
		return fmt.Errorf("key id is required; run auth first")
	}
	privateKey, err := readPrivateKeyWithDeps(deps, cfg.KeyPath)
	if err != nil {
		return err
	}
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}
	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	lab, err := client.getLab(ctx, target.LabID)
	if err != nil {
		return err
	}
	// With two arguments the first names the problem; with one it names the
	// problem only when it is one of the lab's problem ids.
	argProblem, submissionID := "", ""
	switch {
	case len(args) == 2:
		argProblem, submissionID = args[0], strings.TrimSpace(args[1])
	case len(args) == 1 && lab.problem(args[0]) != nil:
		argProblem = args[0]
	case len(args) == 1:
		submissionID = strings.TrimSpace(args[0])
	}
	problem, err := target.requireProblem(lab, argProblem, deps.BinaryName, "history")
	if err != nil {
		return err
	}
	if submissionID != "" {
		var detail submissionDetailResponse
		if err := withLineSpinner(deps, "Loading submission…", func() error {
			var fetchErr error
			detail, fetchErr = client.getSubmissionDetail(ctx, lab.ID, problem.ID, submissionID, cfg, privateKey)
			return fetchErr
		}); err != nil {
			return err
		}
		return renderSubmissionDetailView(deps.Out, lab.problemTitle(*problem), problem.Metrics, detail)
	}
	var history historyResponse
	if err := withLineSpinner(deps, "Loading history…", func() error {
		var fetchErr error
		history, fetchErr = client.getHistory(ctx, lab.ID, problem.ID, cfg, privateKey)
		return fetchErr
	}); err != nil {
		return err
	}
	return renderHistory(deps.Out, deps.BinaryName, lab.problemTitle(*problem), problem.ID, history)
}

func runNick(ctx context.Context, deps *Dependencies, nickname string) error {
	cfg, err := resolveConfig(deps)
	if err != nil {
		return err
	}
	if cfg.KeyID == 0 {
		return fmt.Errorf("key id is required; run auth first")
	}
	privateKey, err := readPrivateKeyWithDeps(deps, cfg.KeyPath)
	if err != nil {
		return err
	}
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}
	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	var profile profileResponse
	if err := withLineSpinner(deps, "Updating nickname…", func() error {
		var updateErr error
		profile, updateErr = client.updateProfileNickname(ctx, nickname, cfg, privateKey)
		return updateErr
	}); err != nil {
		return err
	}
	theme := ui.DefaultTheme()
	fmt.Fprintln(deps.Out, theme.SuccessStyle.Render("✓")+" "+theme.TitleStyle.Render("Nickname updated")+"  "+
		theme.ValueStyle.Render(profile.Nickname))
	return nil
}

func runTrack(ctx context.Context, deps *Dependencies, args []string) error {
	argProblem, track := "", args[len(args)-1]
	if len(args) == 2 {
		argProblem = args[0]
	}
	cfg, err := resolveConfig(deps)
	if err != nil {
		return err
	}
	target, err := resolveLabTarget(deps, cfg)
	if err != nil {
		return err
	}
	if cfg.KeyID == 0 {
		return fmt.Errorf("key id is required; run auth first")
	}
	privateKey, err := readPrivateKeyWithDeps(deps, cfg.KeyPath)
	if err != nil {
		return err
	}
	serverURL, err := resolveServerURL(deps)
	if err != nil {
		return err
	}
	client, err := newAPIClient(serverURL, deps.HTTPClient, deps.Now)
	if err != nil {
		return err
	}
	var (
		lab     labView
		problem *problemView
		choice  trackResponse
	)
	if err := withLineSpinner(deps, "Updating track…", func() error {
		var fetchErr error
		lab, fetchErr = client.getLab(ctx, target.LabID)
		if fetchErr != nil {
			return fetchErr
		}
		problem, fetchErr = target.requireProblem(lab, argProblem, deps.BinaryName, "track")
		if fetchErr != nil {
			return fetchErr
		}
		if !problem.Board.Pick {
			return fmt.Errorf("track selection is disabled")
		}
		if !manifestHasMetric(problem.Metrics, track) {
			return fmt.Errorf("invalid track")
		}
		choice, fetchErr = client.updateTrack(ctx, lab.ID, problem.ID, track, cfg, privateKey)
		return fetchErr
	}); err != nil {
		return err
	}
	theme := ui.DefaultTheme()
	fmt.Fprintln(deps.Out, theme.SuccessStyle.Render("✓")+" "+theme.TitleStyle.Render("Track set")+"  "+
		theme.MutedStyle.Render(lab.problemTitle(*problem))+"  "+theme.ValueStyle.Render(choice.Track))
	return nil
}

func resolveServerURL(deps *Dependencies) (string, error) {
	cfg, err := resolveConfig(deps)
	if err != nil {
		return "", err
	}
	serverURL := strings.TrimSpace(cfg.ServerURL)
	if serverURL == "" {
		return "", fmt.Errorf("server URL is required")
	}
	return serverURL, nil
}

func labPath(labID string) string {
	return "/api/labs/" + labID
}

func problemPath(labID, problemID, suffix string) string {
	return "/api/labs/" + labID + "/problems/" + problemID + suffix
}

func (c *apiClient) listLabs(ctx context.Context) ([]labView, error) {
	req, err := c.base.NewRequest(ctx, http.MethodGet, "/api/labs", nil)
	if err != nil {
		return nil, err
	}
	var result labListResponse
	if err := c.doJSON(req, &result); err != nil {
		return nil, err
	}
	return result.Labs, nil
}

func (c *apiClient) getLab(ctx context.Context, labID string) (labView, error) {
	req, err := c.base.NewRequest(ctx, http.MethodGet, labPath(labID), nil)
	if err != nil {
		return labView{}, err
	}
	var result labView
	if err := c.doJSON(req, &result); err != nil {
		return labView{}, err
	}
	return result, nil
}

// getSignedLab fetches the lab detail as the signed-in user, so the response
// carries the viewer's standing on each problem.
func (c *apiClient) getSignedLab(ctx context.Context, labID string, cfg config.Config, private ed25519.PrivateKey) (labView, error) {
	req, err := c.signedRequest(ctx, http.MethodGet, labPath(labID), nil, cfg, private)
	if err != nil {
		return labView{}, err
	}
	var result labView
	if err := c.doJSON(req, &result); err != nil {
		return labView{}, err
	}
	return result, nil
}

func boardPath(labID, problemID, by string) string {
	path := problemPath(labID, problemID, "/board")
	if strings.TrimSpace(by) != "" {
		path += "?by=" + url.QueryEscape(by)
	}
	return path
}

func (c *apiClient) getBoard(ctx context.Context, labID, problemID, by string) (boardResponse, error) {
	req, err := c.base.NewRequest(ctx, http.MethodGet, boardPath(labID, problemID, by), nil)
	if err != nil {
		return boardResponse{}, err
	}
	var result boardResponse
	if err := c.doJSON(req, &result); err != nil {
		return boardResponse{}, err
	}
	return result, nil
}

func (c *apiClient) getSignedBoard(ctx context.Context, labID, problemID, by string, cfg config.Config, private ed25519.PrivateKey) (boardResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodGet, boardPath(labID, problemID, by), nil, cfg, private)
	if err != nil {
		return boardResponse{}, err
	}
	var result boardResponse
	if err := c.doJSON(req, &result); err != nil {
		return boardResponse{}, err
	}
	return result, nil
}

func (c *apiClient) getSubmitPrecheck(ctx context.Context, labID, problemID string, cfg config.Config, private ed25519.PrivateKey) (submitPrecheckResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodGet, problemPath(labID, problemID, "/submit/precheck"), nil, cfg, private)
	if err != nil {
		return submitPrecheckResponse{}, err
	}
	var result submitPrecheckResponse
	if err := c.doJSON(req, &result); err != nil {
		return submitPrecheckResponse{}, err
	}
	return result, nil
}

func (c *apiClient) getSubmissionDetail(ctx context.Context, labID, problemID, submissionID string, cfg config.Config, private ed25519.PrivateKey) (submissionDetailResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodGet, problemPath(labID, problemID, "/submissions/"+submissionID), nil, cfg, private)
	if err != nil {
		return submissionDetailResponse{}, err
	}
	var result submissionDetailResponse
	if err := c.doJSON(req, &result); err != nil {
		return submissionDetailResponse{}, err
	}
	return result, nil
}

func (c *apiClient) getHistory(ctx context.Context, labID, problemID string, cfg config.Config, private ed25519.PrivateKey) (historyResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodGet, problemPath(labID, problemID, "/history"), nil, cfg, private)
	if err != nil {
		return historyResponse{}, err
	}
	var result historyResponse
	if err := c.doJSON(req, &result); err != nil {
		return historyResponse{}, err
	}
	return result, nil
}

func (c *apiClient) updateProfileNickname(ctx context.Context, nickname string, cfg config.Config, private ed25519.PrivateKey) (profileResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodPut, "/api/profile", map[string]string{"nickname": nickname}, cfg, private)
	if err != nil {
		return profileResponse{}, err
	}
	var result profileResponse
	if err := c.doJSON(req, &result); err != nil {
		return profileResponse{}, err
	}
	return result, nil
}

func (c *apiClient) updateTrack(ctx context.Context, labID, problemID, track string, cfg config.Config, private ed25519.PrivateKey) (trackResponse, error) {
	req, err := c.signedRequest(ctx, http.MethodPut, problemPath(labID, problemID, "/track"), map[string]string{"track": track}, cfg, private)
	if err != nil {
		return trackResponse{}, err
	}
	var result trackResponse
	if err := c.doJSON(req, &result); err != nil {
		return trackResponse{}, err
	}
	return result, nil
}

func (c *apiClient) signedRequestWithPayload(ctx context.Context, method, path string, body []byte, contentType string, cfg config.Config, private ed25519.PrivateKey, payload auth.Payload) (*http.Request, error) {
	if cfg.KeyID == 0 {
		return nil, fmt.Errorf("key id is required")
	}
	req, err := c.base.NewRequestWithBytes(ctx, method, path, body, contentType)
	if err != nil {
		return nil, err
	}
	signingBytes, err := payload.SigningBytes()
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(private, signingBytes)
	fingerprint, err := keyFingerprintFromPrivateKey(private)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-LabKit-Key-Fingerprint", fingerprint)
	req.Header.Set("X-LabKit-Timestamp", payload.Timestamp.UTC().Format(time.RFC3339Nano))
	req.Header.Set("X-LabKit-Nonce", payload.Nonce)
	req.Header.Set("X-LabKit-Signature", base64.StdEncoding.EncodeToString(sig))
	return req, nil
}

func validateSubmissionFiles(expected []string, paths []string) ([]submissionFile, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("missing required files")
	}
	expectedOrder := append([]string(nil), expected...)
	if len(expectedOrder) == 0 {
		return nil, fmt.Errorf("manifest does not declare submission files")
	}

	provided := make(map[string]string, len(paths))
	for _, path := range paths {
		clean := strings.TrimSpace(path)
		if clean == "" {
			return nil, fmt.Errorf("invalid submission file path")
		}
		name := filepath.Base(clean)
		if _, ok := provided[name]; ok {
			return nil, fmt.Errorf("duplicate file %q", name)
		}
		provided[name] = clean
	}

	missing := make([]string, 0)
	ordered := make([]submissionFile, 0, len(expectedOrder))
	for _, name := range expectedOrder {
		path, ok := provided[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		ordered = append(ordered, submissionFile{Name: name, Path: path, Content: content})
		delete(provided, name)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required files: %s", strings.Join(missing, ", "))
	}
	if len(provided) > 0 {
		extra := make([]string, 0, len(provided))
		for name := range provided {
			extra = append(extra, name)
		}
		sort.Strings(extra)
		return nil, fmt.Errorf("unexpected files: %s", strings.Join(extra, ", "))
	}
	return ordered, nil
}

func buildMultipartSubmission(files []submissionFile) ([]byte, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, file := range files {
		part, err := writer.CreateFormFile("files", file.Name)
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(file.Content); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

func submissionArchiveHash(files []submissionFile) (string, error) {
	sorted := append([]submissionFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, file := range sorted {
		header := &tar.Header{
			Name: file.Name,
			Mode: 0o644,
			Size: int64(len(file.Content)),
		}
		if err := tw.WriteHeader(header); err != nil {
			return "", err
		}
		if _, err := tw.Write(file.Content); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gzw.Close(); err != nil {
		return "", err
	}

	sum := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(sum[:]), nil
}

func submissionFileNames(files []submissionFile) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}

func duplicateLatestSubmission(precheck submitPrecheckResponse, contentHash string) *latestSubmissionHintResponse {
	if precheck.LatestSubmission == nil {
		return nil
	}
	if strings.TrimSpace(precheck.LatestSubmission.ContentHash) != strings.TrimSpace(contentHash) {
		return nil
	}
	return precheck.LatestSubmission
}

func confirmDuplicateSubmission(deps *Dependencies, live *submitLiveRenderer, latest *latestSubmissionHintResponse) (bool, error) {
	if latest == nil {
		return true, nil
	}
	deps = normalizeDependencies(deps)
	theme := ui.DefaultTheme()
	message := "Matches your latest submission"
	if !latest.CreatedAt.IsZero() {
		message += " · " + ui.RelativeTime(latest.CreatedAt, deps.Now())
	}
	hint := "Press Enter to submit anyway, or n to cancel"

	if live == nil {
		if _, err := fmt.Fprintln(deps.Out, theme.WarningStyle.Render("Warning")+"  "+theme.MutedStyle.Render(message)); err != nil {
			return false, err
		}
		return true, nil
	}

	if err := live.SetPrompt(message, hint); err != nil {
		return false, err
	}
	reader := bufio.NewReader(deps.In)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if err := live.ClearPrompt(); err != nil {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer != "n" && answer != "no", nil
}

func renderBoard(out io.Writer, binaryName, title string, problem problemView, board boardResponse) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()

	metricSuffix := ""
	if strings.TrimSpace(board.SelectedMetric) != "" {
		metricSuffix = " · sorted by " + board.SelectedMetric
	}
	count := fmt.Sprintf(" · %d participants", len(board.Rows))
	heading := theme.TitleStyle.Render("Leaderboard") +
		theme.MutedStyle.Render(" · "+title+metricSuffix+count)

	if len(board.Metrics) > 1 {
		tabs := make([]string, len(board.Metrics))
		for i, m := range board.Metrics {
			if m.Selected || strings.EqualFold(m.ID, board.SelectedMetric) {
				tabs[i] = theme.TitleStyle.Render(m.Name)
			} else {
				tabs[i] = theme.MutedStyle.Render(m.Name)
			}
		}
		if _, err := fmt.Fprintln(out, heading+"\n  "+strings.Join(tabs, " · ")); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(out, heading); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if len(board.Rows) == 0 {
		if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render("No ranked submissions yet.")); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render(fmt.Sprintf("Run %s submit %s to put a score on the board.", displayCommandName(binaryName), problem.ID))); err != nil {
			return err
		}
		return renderQuotaSummary(out, board.Quota, "")
	}

	const (
		rankW    = 5
		nickW    = 18
		scoreW   = 8
		updatedW = 8
		gap      = "  "
	)
	rowWidth := rankW + len(gap) + nickW + len(gap) + scoreW + len(gap) + updatedW

	header := ui.PadRight(theme.MutedStyle.Render("#"), rankW) + gap +
		ui.PadRight(theme.MutedStyle.Render("NICKNAME"), nickW) + gap +
		ui.PadRight(theme.MutedStyle.Render("SCORE"), scoreW) + gap +
		theme.MutedStyle.Render("UPDATED")
	if _, err := fmt.Fprintln(out, "  "+header); err != nil {
		return err
	}
	sep := theme.SeparatorStyle.Render(strings.Repeat("─", rowWidth))
	if _, err := fmt.Fprintln(out, "  "+sep); err != nil {
		return err
	}

	selected := problemMetric(problem, board.SelectedMetric)
	trackBased := false
	for _, row := range board.Rows {
		if strings.TrimSpace(row.Track) != "" {
			trackBased = true
			break
		}
	}

	maxScore := float32(0)
	for _, row := range board.Rows {
		if row.Rank == 0 {
			continue
		}
		for _, s := range row.Scores {
			if s.MetricID == board.SelectedMetric && s.Value > maxScore {
				maxScore = s.Value
			}
		}
	}

	now := time.Now()
	for _, row := range board.Rows {
		scoreVal := float32(0)
		for _, s := range row.Scores {
			if s.MetricID == board.SelectedMetric {
				scoreVal = s.Value
			}
		}
		scoreStr := formatMetricValue(selected, float64(scoreVal))
		updatedStr := ui.RelativeTime(row.UpdatedAt, now)

		displayName := row.Nickname
		if row.CurrentUser {
			displayName = fmt.Sprintf("you (%s)", row.Nickname)
		}

		displayRank := row.Rank
		participates := boardRowParticipatesInSelectedTrack(trackBased, board.SelectedMetric, row.Track)

		var fgColor, bgColor lipgloss.Color
		switch {
		case row.CurrentUser && participates:
			fgColor = lipgloss.Color("#9ece6a")
			bgColor = lipgloss.Color("#1f2d1a")
		case row.CurrentUser && !participates:
			fgColor = lipgloss.Color("#7fb86a")
			bgColor = lipgloss.Color("#2a3d28")
		case displayRank == 1:
			fgColor = lipgloss.Color("#e0af68")
			bgColor = lipgloss.Color("#2a2015")
		default:
			fgColor = lipgloss.Color("#7a819c")
			bgColor = lipgloss.Color("#1a1b26")
		}

		var renderedRank string
		if displayRank > 0 {
			renderedRank = renderBoardRankBadge(theme, displayRank)
		} else {
			renderedRank = ui.PadRight(theme.MutedStyle.Render("—"), rankW)
		}
		restRow := ui.PadRight(displayName, nickW) + gap +
			ui.PadRight(scoreStr, scoreW) + gap +
			ui.PadRight(updatedStr, updatedW)

		fillFraction := 0.0
		if displayRank > 0 && maxScore > 0 {
			fillFraction = float64(scoreVal) / float64(maxScore)
		}

		rendered := "  " + renderedRank + gap + ui.BgFillRow(restRow, fillFraction, fgColor, bgColor)
		if _, err := fmt.Fprintln(out, rendered); err != nil {
			return err
		}
	}

	return renderQuotaSummary(out, board.Quota, "")
}

func boardRowParticipatesInSelectedTrack(trackBased bool, selectedMetric, rowTrack string) bool {
	if !trackBased {
		return true
	}
	return strings.TrimSpace(rowTrack) != "" && strings.EqualFold(rowTrack, selectedMetric)
}

func renderHistory(out io.Writer, binaryName, title, problemID string, history historyResponse) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	now := time.Now()

	count := fmt.Sprintf("  %s", theme.MutedStyle.Render(fmt.Sprintf("%d submissions", len(history.Submissions))))
	heading := theme.TitleStyle.Render("Submission history") + theme.MutedStyle.Render(" · "+title)
	if _, err := fmt.Fprintln(out, heading+"\n"); err != nil {
		return err
	}
	if len(history.Submissions) == 0 {
		if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render("No submissions yet.")); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render(fmt.Sprintf("Run %s submit %s to create your first submission.", displayCommandName(binaryName), problemID))); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, count); err != nil {
			return err
		}
		return renderQuotaSummary(out, history.Quota, "")
	}

	const (
		statusW  = 10
		verdictW = 10
		gap      = "  "
	)
	idW := len("ID")
	for _, item := range history.Submissions {
		if len(item.ID) > idW {
			idW = len(item.ID)
		}
	}
	if idW < 12 {
		idW = 12
	}
	header := ui.PadRight(theme.MutedStyle.Render("ID"), idW) + gap +
		ui.PadRight(theme.MutedStyle.Render("STATUS"), statusW) + gap +
		ui.PadRight(theme.MutedStyle.Render("VERDICT"), verdictW) + gap +
		theme.MutedStyle.Render("SUBMITTED")
	rowWidth := idW + len(gap) + statusW + len(gap) + verdictW + len(gap) + 10
	sep := theme.SeparatorStyle.Render(strings.Repeat("─", rowWidth))

	if _, err := fmt.Fprintln(out, "  "+header); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "  "+sep); err != nil {
		return err
	}

	for _, item := range history.Submissions {
		var statusStr string
		switch strings.ToLower(item.Status) {
		case "completed", "done":
			statusStr = theme.SuccessStyle.Render(item.Status)
		case "failed", "error":
			statusStr = theme.ErrorStyle.Render(item.Status)
		case "queued", "pending":
			statusStr = theme.WarningStyle.Render(item.Status)
		case "running":
			statusStr = theme.InfoStyle.Render(item.Status)
		default:
			statusStr = theme.MutedStyle.Render(item.Status)
		}

		var verdictStr string
		switch strings.ToLower(item.Verdict) {
		case "scored", "passed":
			verdictStr = theme.SuccessStyle.Render(item.Verdict)
		case "failed", "error":
			verdictStr = theme.ErrorStyle.Render(item.Verdict)
		default:
			verdictStr = theme.MutedStyle.Render(item.Verdict)
		}
		if strings.TrimSpace(item.Verdict) == "" {
			verdictStr = theme.MutedStyle.Render("—")
		}

		submittedStr := theme.MutedStyle.Render(ui.RelativeTime(item.CreatedAt, now))
		if item.Late {
			submittedStr += theme.WarningStyle.Render(" · late")
		}

		row := ui.PadRight(theme.ValueStyle.Render(item.ID), idW) + gap +
			ui.PadRight(statusStr, statusW) + gap +
			ui.PadRight(verdictStr, verdictW) + gap +
			submittedStr

		if _, err := fmt.Fprintln(out, "  "+row); err != nil {
			return err
		}
	}

	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, count); err != nil {
		return err
	}
	return renderQuotaSummary(out, history.Quota, "")
}

func renderBoardRankBadge(theme ui.Theme, rank int) string {
	switch rank {
	case 1:
		return lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0f111a")).
			Background(lipgloss.Color("#e0af68")).
			Padding(0, 1).
			Render("1ST")
	case 2:
		return lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0f111a")).
			Background(lipgloss.Color("#b7c1d3")).
			Padding(0, 1).
			Render("2ND")
	case 3:
		return lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0f111a")).
			Background(lipgloss.Color("#c8925b")).
			Padding(0, 1).
			Render("3RD")
	default:
		return ui.PadRight(theme.MutedStyle.Render(fmt.Sprintf("%d", rank)), 5)
	}
}

// formatMetricValue renders a score the way its metric reads: a pass
// metric's 0/1 as words, anything else as the number and its unit.
func formatMetricValue(metric manifest.MetricSection, value float64) string {
	if metric.Kind == manifest.MetricKindPass {
		if value == 1 {
			return "passed"
		}
		return "not yet"
	}
	return formatScoreValue(value, metric.Unit)
}

// problemMetric returns the problem's metric with this id, or a bare
// metric carrying only the id when the manifest does not declare it.
func problemMetric(problem problemView, metricID string) manifest.MetricSection {
	for _, metric := range problem.Metrics {
		if metric.ID == metricID {
			return metric
		}
	}
	return manifest.MetricSection{ID: metricID}
}

func displayCommandName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "labkit"
	}
	return trimmed
}

func manifestHasMetric(metrics []manifest.MetricSection, wanted string) bool {
	for _, metric := range metrics {
		if metric.ID == wanted {
			return true
		}
	}
	return false
}

func renderSubmissionTaskStart(out io.Writer, labID string) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	title := theme.InfoStyle.Render("●") + " " + theme.TitleStyle.Render("Submitting") + "  " + theme.ValueStyle.Render(labID)
	_, err := fmt.Fprintln(out, title)
	return err
}

func renderSubmissionCancelled(out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	_, err := fmt.Fprintln(out, theme.MutedStyle.Render("Submission cancelled"))
	return err
}

func renderSubmitPrecheckUnavailable(out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	_, err := fmt.Fprintln(out, theme.MutedStyle.Render("Precheck unavailable, continuing submit"))
	return err
}

func appendSubmissionStatus(history []string, status string) []string {
	normalized := strings.TrimSpace(status)
	if normalized == "" {
		return history
	}
	if len(history) > 0 && history[len(history)-1] == normalized {
		return history
	}
	return append(history, normalized)
}

func renderSubmissionStatusSummary(out io.Writer, statuses []string) error {
	if out == nil {
		out = io.Discard
	}
	if len(statuses) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(out, "  state   %s\n", strings.Join(statuses, " -> "))
	return err
}

func renderSubmissionSummary(out io.Writer, submission submissionResponse, verdict, elapsed string) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	title := theme.InfoStyle.Render("●") + " " + theme.TitleStyle.Render("Submitted") + "  " +
		theme.MutedStyle.Render("(detached)")
	if _, err := fmt.Fprintln(out, title); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "  %s  %s\n",
		theme.MutedStyle.Render("id"),
		theme.ValueStyle.Render(submission.ID)); err != nil {
		return err
	}
	return renderQuotaSummary(out, submission.Quota, "")
}

// renderLateNotice tells the user a submission was made after the deadline.
func renderLateNotice(out io.Writer, submission submissionResponse) error {
	if !submission.Late {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	_, err := fmt.Fprintln(out, "  "+theme.WarningStyle.Render("Recorded as a late submission; it does not appear on the leaderboard."))
	return err
}

func renderQuotaSummary(out io.Writer, quota *quotaSummaryResponse, freeVerdict string) error {
	if quota == nil {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	detail := fmt.Sprintf("%d/%d used", quota.Used, quota.Daily)
	if strings.TrimSpace(freeVerdict) != "" {
		detail = strings.TrimSpace(freeVerdict) + " is free"
	} else if quota.Left <= 0 && strings.TrimSpace(quota.ResetHint) != "" {
		detail = "resets at " + strings.TrimSpace(quota.ResetHint)
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	line := fmt.Sprintf("Quota  %d left today · %s", quota.Left, detail)
	if quota.Bonus != nil && quota.Bonus.Remaining > 0 {
		line += fmt.Sprintf(" · %d bonus left", quota.Bonus.Remaining)
	}
	if _, err := fmt.Fprintln(out, "  "+theme.MutedStyle.Render(line)); err != nil {
		return err
	}
	if quota.Left <= 0 && quota.Bonus != nil && quota.Bonus.Remaining > 0 && strings.TrimSpace(freeVerdict) == "" {
		hint := fmt.Sprintf("Daily quota exhausted — next submission will spend 1 bonus credit (%d remaining).", quota.Bonus.Remaining)
		if _, err := fmt.Fprintln(out, "       "+theme.MutedStyle.Render(hint)); err != nil {
			return err
		}
	}
	return nil
}

func quotaSummaryFreeVerdict(detail submissionDetailResponse) string {
	if strings.TrimSpace(detail.QuotaState) != "free" {
		return ""
	}
	return strings.TrimSpace(detail.Verdict)
}

func renderSubmissionFinal(out io.Writer, title string, metrics []manifest.MetricSection, detail submissionDetailResponse) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()

	block, isFailure := submissionResultBlock(theme, detail, true)

	var prefix string
	if isFailure {
		prefix = theme.ErrorStyle.Render("✗")
	} else {
		prefix = theme.SuccessStyle.Render("✓")
	}
	titleLine := prefix + " " + theme.TitleStyle.Render("Submitted") + theme.MutedStyle.Render(" · "+title)

	if _, err := fmt.Fprintln(out, titleLine); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, block.Render()); err != nil {
		return err
	}

	if !isFailure && len(detail.Scores) > 0 {
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
		if err := renderSubmissionScores(out, metrics, detail.Scores); err != nil {
			return err
		}
	}
	return renderQuotaSummary(out, detail.Quota, quotaSummaryFreeVerdict(detail))
}

func renderSubmissionDetailView(out io.Writer, title string, metrics []manifest.MetricSection, detail submissionDetailResponse) error {
	if out == nil {
		out = io.Discard
	}
	theme := ui.DefaultTheme()
	block, _ := submissionResultBlock(theme, detail, false)

	if _, err := fmt.Fprintln(out, theme.TitleStyle.Render("Submission details")+theme.MutedStyle.Render(" · "+title)); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, block.Render()); err != nil {
		return err
	}
	if len(detail.Scores) > 0 {
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
		if err := renderSubmissionScores(out, metrics, detail.Scores); err != nil {
			return err
		}
	}
	detailLines := renderSubmissionDetailLines(detail.Detail)
	if len(detailLines) == 0 && strings.TrimSpace(detail.Message) != "" {
		detailLines = []string{detail.Message}
	}
	if len(detailLines) == 0 {
		return renderQuotaSummary(out, detail.Quota, quotaSummaryFreeVerdict(detail))
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	for _, line := range detailLines {
		if _, err := fmt.Fprintln(out, "  "+line); err != nil {
			return err
		}
	}
	return renderQuotaSummary(out, detail.Quota, quotaSummaryFreeVerdict(detail))
}

func renderSubmissionScores(out io.Writer, metrics []manifest.MetricSection, scores []submissionScoreItem) error {
	if len(scores) == 0 {
		return nil
	}
	theme := ui.DefaultTheme()
	ordered := orderedSubmissionScores(metrics, scores)
	if _, err := fmt.Fprintln(out, theme.LabelStyle.Render("  Scores")); err != nil {
		return err
	}
	width := 0
	for _, score := range ordered {
		if len(score.DisplayLabel) > width {
			width = len(score.DisplayLabel)
		}
	}
	for _, score := range ordered {
		valueStr := theme.SuccessStyle.Render(score.Value)
		if _, err := fmt.Fprintf(out, "  %-*s   %s\n", width, theme.MutedStyle.Render(score.DisplayLabel), valueStr); err != nil {
			return err
		}
	}
	return nil
}

func renderSubmissionFailureDetails(out io.Writer, detail submissionDetailResponse) error {
	lines := renderSubmissionDetailLines(detail.Detail)
	if len(lines) == 0 {
		return nil
	}
	if out == nil {
		out = io.Discard
	}
	if _, err := fmt.Fprintln(out); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "Details"); err != nil {
		return err
	}
	for _, line := range lines {
		if line == "" {
			if _, err := fmt.Fprintln(out); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(out, "  %s\n", line); err != nil {
			return err
		}
	}
	return nil
}

func submissionResultBlock(theme ui.Theme, detail submissionDetailResponse, includeFailureDetails bool) (ui.ResultBlock, bool) {
	elapsed := ""
	if detail.FinishedAt != nil && !detail.CreatedAt.IsZero() {
		elapsed = "   " + detail.FinishedAt.Sub(detail.CreatedAt).Round(time.Second).String()
	}

	passed := strings.EqualFold(detail.Verdict, "scored") || strings.EqualFold(detail.Status, "completed") && detail.Verdict == ""
	failed := !passed && detail.Verdict != ""
	isFailure := failed || strings.EqualFold(detail.Verdict, "failed") || strings.EqualFold(detail.Status, "failed")

	titleStr := theme.SuccessStyle.Render("PASSED") + elapsed
	if isFailure {
		titleStr = theme.ErrorStyle.Render("FAILED") + elapsed
	}

	detailLines := []string(nil)
	if includeFailureDetails && isFailure {
		detailLines = renderSubmissionDetailLines(detail.Detail)
		if msg := strings.TrimSpace(detail.Message); msg != "" && len(detailLines) == 0 {
			detailLines = []string{msg}
		}
	}

	return ui.ResultBlock{
		Title:   titleStr,
		ID:      detail.ID,
		Details: detailLines,
		Failed:  isFailure,
	}, isFailure
}

type renderedSubmissionScore struct {
	SummaryKey   string
	DisplayLabel string
	Value        string
}

func orderedSubmissionScores(metrics []manifest.MetricSection, scores []submissionScoreItem) []renderedSubmissionScore {
	scoreByID := make(map[string]submissionScoreItem, len(scores))
	for _, score := range scores {
		scoreByID[score.MetricID] = score
	}
	ordered := make([]renderedSubmissionScore, 0, len(scores))
	seen := make(map[string]struct{}, len(scores))
	for _, metric := range metrics {
		score, ok := scoreByID[metric.ID]
		if !ok {
			continue
		}
		label := metric.ID
		if strings.TrimSpace(metric.Name) != "" {
			label = metric.Name
		}
		ordered = append(ordered, renderedSubmissionScore{
			SummaryKey:   metric.ID,
			DisplayLabel: label,
			Value:        formatMetricValue(metric, score.Value),
		})
		seen[metric.ID] = struct{}{}
	}
	extraIDs := make([]string, 0, len(scores))
	for _, score := range scores {
		if _, ok := seen[score.MetricID]; ok {
			continue
		}
		extraIDs = append(extraIDs, score.MetricID)
	}
	sort.Strings(extraIDs)
	for _, metricID := range extraIDs {
		score := scoreByID[metricID]
		ordered = append(ordered, renderedSubmissionScore{
			SummaryKey:   metricID,
			DisplayLabel: metricID,
			Value:        formatScoreValue(score.Value, ""),
		})
	}
	return ordered
}

func compactSubmissionOutcome(status, verdict string) string {
	status = strings.TrimSpace(status)
	verdict = strings.TrimSpace(verdict)
	switch {
	case status != "" && verdict != "":
		return status + "/" + verdict
	case verdict != "":
		return verdict
	default:
		return status
	}
}

func renderSubmissionKV(out io.Writer, label, value string) error {
	if out == nil {
		out = io.Discard
	}
	_, err := fmt.Fprintf(out, "  %-7s %s\n", label, value)
	return err
}

func renderSubmissionDetailLines(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var structured struct {
		Format  string `json:"format"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &structured); err == nil && strings.TrimSpace(structured.Content) != "" {
		lines := []string{}
		if strings.TrimSpace(structured.Format) != "" {
			lines = append(lines, fmt.Sprintf("detail (%s):", structured.Format))
		}
		lines = append(lines, structured.Content)
		return lines
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	return []string{trimmed}
}

func renderSubmissionInterruptHint(out io.Writer, submissionID string) error {
	theme := ui.DefaultTheme()
	if _, err := fmt.Fprintln(out, theme.WarningStyle.Render("⚠ Waiting interrupted")); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "  %s is still running on the server.\n  Check results later with %s or %s.\n",
		theme.MutedStyle.Render(submissionID),
		theme.InfoStyle.Render("labkit history"),
		theme.InfoStyle.Render("labkit board"),
	)
	return err
}

func submitWaitInterrupted(out io.Writer, submissionID string) error {
	if err := renderSubmissionInterruptHint(out, submissionID); err != nil {
		return err
	}
	return fmt.Errorf("waiting interrupted")
}

func submitWaitError(out io.Writer, submissionID string, err error) error {
	if errors.Is(err, context.Canceled) {
		return submitWaitInterrupted(out, submissionID)
	}
	return err
}

func submissionIsTerminal(status string) bool {
	switch strings.TrimSpace(strings.ToLower(status)) {
	case "queued", "running", "":
		return false
	default:
		return true
	}
}

func formatScoreValue(value float64, unit string) string {
	if strings.TrimSpace(unit) == "" {
		return fmt.Sprintf("%g", value)
	}
	return fmt.Sprintf("%g%s", value, unit)
}
