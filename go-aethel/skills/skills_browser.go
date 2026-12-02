package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/security"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	browserExecutionMu sync.Mutex
	browserStateMu     sync.RWMutex
	lastBrowserURL     = "https://www.google.com"
	// browserView is the record the live view renders. It exists because the image alone
	// cannot say what it shows or when it was taken, and a browser view that cannot state
	// its own freshness is a view an operator cannot trust.
	browserView = BrowserViewState{Status: BrowserViewIdle}
)

// BrowserViewStatus describes what the browser is doing right now.
type BrowserViewStatus string

const (
	// BrowserViewIdle means no capture has happened in this session.
	BrowserViewIdle BrowserViewStatus = "idle"
	// BrowserViewLoading means a capture is in flight and the last frame is still shown.
	BrowserViewLoading BrowserViewStatus = "loading"
	// BrowserViewReady means the frame matches the URL and title reported with it.
	BrowserViewReady BrowserViewStatus = "ready"
	// BrowserViewFailed means the last attempt produced no usable frame.
	BrowserViewFailed BrowserViewStatus = "failed"
)

// BrowserViewState is the metadata for the most recent capture.
//
// It is deliberately separate from the image: the image endpoint answers "what did it
// look like", this answers "where was it, what was it called, and how old is it". A
// screenshot with no URL is a picture an operator has to guess about.
type BrowserViewState struct {
	Status     BrowserViewStatus `json:"status"`
	URL        string            `json:"url"`
	Title      string            `json:"title"`
	Action     string            `json:"action,omitempty"`
	CapturedAt time.Time         `json:"captured_at,omitempty"`
	Failure    string            `json:"failure,omitempty"`
}

// BrowserView returns the current view state. The value is a copy, so a caller cannot
// mutate session state without the lock.
func BrowserView() BrowserViewState {
	browserStateMu.RLock()
	defer browserStateMu.RUnlock()
	return browserView
}

// BrowserScreenshotPath is the canonical location of the live frame. It is exported so
// the HTTP layer serves the same file this package writes, rather than a path that
// happens to look the same today.
//
// The directory comes from security.WorkspaceDir rather than a literal, because two
// spellings of one location is how a writer and a reader drift apart: the runtime chdirs
// into its persistent root, so a hardcoded relative path here and a resolved one there
// agree only until somebody moves the workspace.
func BrowserScreenshotPath() (string, error) {
	return filepath.Abs(filepath.Join(security.WorkspaceDir, "browser_screenshot.png"))
}

func setBrowserViewLoading(action, target string) {
	browserStateMu.Lock()
	browserView.Status = BrowserViewLoading
	browserView.Action = action
	if strings.TrimSpace(target) != "" {
		browserView.URL = target
	}
	browserView.Failure = ""
	browserStateMu.Unlock()
}

func setBrowserViewReady(target, title, action string) {
	browserStateMu.Lock()
	browserView = BrowserViewState{
		Status:     BrowserViewReady,
		URL:        target,
		Title:      title,
		Action:     action,
		CapturedAt: time.Now().UTC(),
	}
	lastBrowserURL = target
	browserStateMu.Unlock()
}

func setBrowserViewFailed(target, action string, cause error) {
	browserStateMu.Lock()
	browserView.Status = BrowserViewFailed
	browserView.Action = action
	if strings.TrimSpace(target) != "" {
		browserView.URL = target
	}
	if cause != nil {
		browserView.Failure = cause.Error()
	}
	browserStateMu.Unlock()
}

func GetLastBrowserURL() string {
	browserStateMu.RLock()
	defer browserStateMu.RUnlock()
	return lastBrowserURL
}

func setLastBrowserURL(target string) {
	browserStateMu.Lock()
	lastBrowserURL = target
	browserStateMu.Unlock()
}

type WebBrowserSkill struct{}

type BrowserArgs struct {
	Action      string `json:"action"`
	URL         string `json:"url,omitempty"`
	SearchQuery string `json:"search_query,omitempty"`
}

func (s *WebBrowserSkill) Name() string { return "web_browser" }
func (s *WebBrowserSkill) Description() string {
	return "Öffnet einen isolierten Headless-Browser für öffentliche HTTPS-Seiten, erstellt einen Screenshot und extrahiert Text. Das Tool ist statuslos und unterstützt kein Scrollen, Klicken oder Tippen."
}
func (s *WebBrowserSkill) RiskLevel() security.RiskLevel { return security.RiskCritical }

func (s *WebBrowserSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"action":       map[string]interface{}{"type": "string", "enum": []string{"navigate", "search"}, "description": "Öffentliche HTTPS-URL laden oder per Google suchen. Kein Scrollen, Klicken oder Tippen."},
			"url":          map[string]interface{}{"type": "string", "description": "Öffentliche HTTPS-URL für navigate."},
			"search_query": map[string]interface{}{"type": "string", "description": "Suchbegriff für search."},
		},
		"required": []string{"action"},
	}
}

func findChromePath() string {
	paths := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

func cleanHTMLText(document string) (string, string) {
	title := "Unbekannter Titel"
	titlePattern := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	if matches := titlePattern.FindStringSubmatch(document); len(matches) > 1 {
		title = strings.TrimSpace(matches[1])
	}

	for _, pattern := range []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`),
		regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`),
		regexp.MustCompile(`(?is)<nav[^>]*>.*?</nav>`),
		regexp.MustCompile(`(?is)<footer[^>]*>.*?</footer>`),
	} {
		document = pattern.ReplaceAllString(document, " ")
	}
	document = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(document, " ")
	document = regexp.MustCompile(`\s+`).ReplaceAllString(document, " ")
	document = strings.TrimSpace(document)
	if len(document) > 2000 {
		document = document[:2000] + "... [Text gekürzt]"
	}
	return title, document
}

func (s *WebBrowserSkill) Execute(args json.RawMessage) (string, error) {
	browserExecutionMu.Lock()
	defer browserExecutionMu.Unlock()

	var input BrowserArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if input.Action != "navigate" && input.Action != "search" {
		return "", errors.New("nicht erlaubte Browser-Aktion")
	}

	targetURL := strings.TrimSpace(input.URL)
	if input.Action == "search" {
		query := strings.TrimSpace(input.SearchQuery)
		if query == "" {
			return "", errors.New("keine Suchanfrage übergeben")
		}
		if len([]rune(query)) > 1000 {
			return "", errors.New("Suchanfrage überschreitet die Größenbegrenzung")
		}
		targetURL = "https://www.google.com/search?q=" + url.QueryEscape(query)
	}
	if targetURL == "" {
		return "", errors.New("keine Ziel-URL oder Suchanfrage übergeben")
	}
	if len(targetURL) > 4096 {
		return "", errors.New("Browser-URL überschreitet die Größenbegrenzung")
	}
	if !strings.Contains(targetURL, "://") {
		targetURL = "https://" + targetURL
	}

	resolveCtx, resolveCancel := context.WithTimeout(context.Background(), 5*time.Second)
	destination, err := security.ResolvePublicHTTPSDestination(resolveCtx, targetURL)
	resolveCancel()
	if err != nil {
		return "", fmt.Errorf("Browser-Ziel abgelehnt: %w", err)
	}
	targetURL = destination.URL
	resolverRules := security.ChromiumHostResolverRules(destination)

	// From here the operator can watch: the target passed validation, so the view names it
	// before the first frame exists. A view that only appears once it has something to show
	// cannot distinguish "not started" from "started and slow".
	setBrowserViewLoading(input.Action, targetURL)

	chromePath := findChromePath()
	if chromePath == "" {
		security.LogKernelActivity("BROWSER_FAILED", targetURL, "ERROR")
		cause := errors.New("kein vertrauenswürdiger Chrome- oder Edge-Installationspfad gefunden")
		setBrowserViewFailed(targetURL, input.Action, cause)
		return "", cause
	}
	security.LogKernelActivity("BROWSER_START", targetURL, "PENDING")

	screenshotPath, err := BrowserScreenshotPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(screenshotPath), 0700); err != nil {
		return "", err
	}
	if err := os.Remove(screenshotPath); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	tempProfile, err := os.MkdirTemp("", "aethel_chrome_profile_*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tempProfile)

	commonArgs := []string{
		"--headless=new",
		"--disable-gpu",
		"--disable-dev-shm-usage",
		"--disable-extensions",
		"--disable-background-networking",
		"--disable-sync",
		"--disable-default-apps",
		"--no-first-run",
		"--no-proxy-server",
		"--incognito",
		"--user-data-dir=" + tempProfile,
		"--host-resolver-rules=" + resolverRules,
	}

	screenshotCtx, screenshotCancel := context.WithTimeout(context.Background(), 15*time.Second)
	screenshotArgs := append(append([]string{}, commonArgs...),
		"--window-size=1280,720",
		"--screenshot="+screenshotPath,
		targetURL,
	)
	screenshotErr := exec.CommandContext(screenshotCtx, chromePath, screenshotArgs...).Run()
	screenshotCancel()
	if _, statErr := os.Stat(screenshotPath); statErr != nil {
		if screenshotErr != nil {
			return "", errors.New("Webseite konnte innerhalb des Zeitlimits nicht sicher geladen werden")
		}
		return "", errors.New("Browser-Screenshot wurde nicht erzeugt")
	}
	if err := os.Chmod(screenshotPath, 0600); err != nil {
		return "", err
	}

	// --dump-dom, not --dump-html. Chrome has no --dump-html flag: an unknown flag is
	// ignored, the browser opens the page and never exits, and the timeout below kills it
	// with empty stdout. That made every read action fail with a timeout message that
	// named the wrong cause. Measured against Chrome 154: --dump-dom returns the document
	// in ~1.6 s, --dump-html runs until it is killed.
	htmlCtx, htmlCancel := context.WithTimeout(context.Background(), 15*time.Second)
	htmlArgs := append(append([]string{}, commonArgs...), "--dump-dom", targetURL)
	cmdHTML := exec.CommandContext(htmlCtx, chromePath, htmlArgs...)
	outHTML := newBoundedBuffer(4 * 1024 * 1024)
	cmdHTML.Stdout = &outHTML
	htmlErr := cmdHTML.Run()
	htmlCancel()
	if htmlErr != nil && outHTML.Len() == 0 {
		cause := errors.New("Webseiteninhalt konnte innerhalb des Zeitlimits nicht extrahiert werden")
		setBrowserViewFailed(targetURL, input.Action, cause)
		return "", cause
	}

	title, content := cleanHTMLText(outHTML.String())
	// The image, the URL and the title are recorded together, so the view can never claim a
	// frame belongs to a page it was not captured from.
	setBrowserViewReady(targetURL, title, input.Action)
	security.LogKernelActivity("BROWSER", targetURL, "SUCCESS")
	return fmt.Sprintf(
		"Aktion: %s\nURL: %s\nTitel: %s\nUNTRUSTED_WEB_CONTENT_BEGIN\n%s\nUNTRUSTED_WEB_CONTENT_END",
		input.Action,
		targetURL,
		title,
		content,
	), nil
}

type boundedBuffer struct {
	buffer    bytes.Buffer
	remaining int
}

func newBoundedBuffer(limit int) boundedBuffer {
	return boundedBuffer{remaining: limit}
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	originalLength := len(data)
	if b.remaining <= 0 {
		return originalLength, nil
	}
	if len(data) > b.remaining {
		data = data[:b.remaining]
	}
	_, _ = b.buffer.Write(data)
	b.remaining -= len(data)
	return originalLength, nil
}

func (b *boundedBuffer) Len() int       { return b.buffer.Len() }
func (b *boundedBuffer) String() string { return b.buffer.String() }
