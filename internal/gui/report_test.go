// ==============================================================================
// Program: report_test.go
// Programmer: Ethan-da-Tech-Wizard
// Last Modified: November 18, 2026
// Purpose: Automated test suite verifying functional correctness, boundary conditions, edge cases, and deterministic outputs.
// ==============================================================================

package gui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codelens-local/internal/cli"
	"codelens-local/internal/scanner"
	"codelens-local/internal/stackdetect"
	"codelens-local/internal/structure"
	"codelens-local/internal/symbols"
	"codelens-local/internal/validate"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// TestMain installs Fyne's headless test driver once for the whole package,
// so widget-construction code under test (which calls theme.Color and other
// fyne.CurrentApp()-dependent APIs) works with no real display, no GPU, and
// no window manager — exactly the environment CI runs in.
func TestMain(m *testing.M) {
	test.NewApp()
	os.Exit(m.Run())
}

func samplePipelineResult() cli.PipelineResult {
	return cli.PipelineResult{
		Root:   "/project",
		OutDir: "/project/codelens-out",
		Files: []scanner.FileInfo{
			{Path: "main.go", Language: "Go", LineCount: 10},
		},
		Stack: stackdetect.Report{
			Summary: "Go",
			Tech:    []stackdetect.Tech{{Name: "Go", Category: "language", EvidenceFile: "go.mod"}},
		},
		Folders: []structure.Folder{{Path: ".", Role: "Root files", FileCount: 1}},
		Entries: []structure.EntryPoint{{Path: "main.go", Reason: "Go main package convention"}},
		Symbols: []symbols.Symbol{
			{File: "main.go", Kind: "function", Name: "main", StartLine: 3, Signature: "func main()"},
			{File: "main.go", Kind: "import", Name: "fmt", StartLine: 1},
		},
		Index: cli.IndexStats{Path: "/project/codelens-out/codelens.db", Files: 1, Symbols: 2, SearchRows: 1},
	}
}

func TestBuildReportTabsHasExpectedTabsInOrder(t *testing.T) {
	res := samplePipelineResult()
	a := &App{}

	tabs, ok := a.buildReportTabs(res).(*container.AppTabs)
	if !ok {
		t.Fatalf("buildReportTabs did not return *container.AppTabs")
	}

	want := []string{
		"Summary", "Tech Stack", "Folders", "Entry Points",
		"Functions & Classes", "Imports", "AI Summaries", "Diagram", "Architecture", "Ask",
	}
	if len(tabs.Items) != len(want) {
		t.Fatalf("tab count = %d, want %d", len(tabs.Items), len(want))
	}
	for i, name := range want {
		if tabs.Items[i].Text != name {
			t.Errorf("tab %d = %q, want %q", i, tabs.Items[i].Text, name)
		}
		if tabs.Items[i].Content == nil {
			t.Errorf("tab %q has nil content", name)
		}
	}
}

func TestBuildReportTabsHandlesEmptyResult(t *testing.T) {
	a := &App{}
	if got := a.buildReportTabs(cli.PipelineResult{}); got == nil {
		t.Fatal("buildReportTabs(empty) returned nil")
	}
}

func TestNewAISummariesTabDisabledShowsPlaceholder(t *testing.T) {
	res := samplePipelineResult() // LLM zero-value: Enabled=false
	if got := (&App{}).newAISummariesTab(res); got == nil {
		t.Fatal("newAISummariesTab returned nil")
	}
}

func TestNewAISummariesTabRendersOverviewAndFiles(t *testing.T) {
	res := samplePipelineResult()
	res.LLM = cli.LLMResult{
		Enabled:         true,
		ProjectOverview: "A small Go program.",
		FileSummaries: map[string]validate.FileExplanation{
			"main.go": {
				FileSummary:        "Entry point.",
				SymbolExplanations: []validate.SymbolExplanation{{Name: "main", Explanation: "Starts the program."}},
			},
		},
		Stalled: []string{"broken.go"},
	}
	if got := (&App{}).newAISummariesTab(res); got == nil {
		t.Fatal("newAISummariesTab returned nil")
	}
}

func TestFilterSymbolsByNameAndFile(t *testing.T) {
	all := []symbols.Symbol{
		{File: "main.go", Name: "main"},
		{File: "util.go", Name: "helper"},
		{File: "util.go", Name: "otherFn"},
	}

	if got := filterSymbols(all, ""); len(got) != 3 {
		t.Fatalf("empty query = %d results, want 3", len(got))
	}
	if got := filterSymbols(all, "  "); len(got) != 3 {
		t.Fatalf("whitespace query = %d results, want 3", len(got))
	}
	if got := filterSymbols(all, "MAIN"); len(got) != 1 || got[0].Name != "main" {
		t.Fatalf("case-insensitive name filter = %+v, want just 'main'", got)
	}
	if got := filterSymbols(all, "util"); len(got) != 2 {
		t.Fatalf("file filter = %d results, want 2", len(got))
	}
	if got := filterSymbols(all, "nope"); len(got) != 0 {
		t.Fatalf("no-match filter = %d results, want 0", len(got))
	}
}

func TestNewDiagramViewDoesNotPanicOnEmptyInputs(t *testing.T) {
	if got := newDiagramView(nil, stackdetect.Report{}, nil, nil, 1.0, "", func(string) {}); got == nil {
		t.Fatal("newDiagramView returned nil")
	}
}

func TestNewDiagramTabBuildsWithZoomControls(t *testing.T) {
	a := &App{pathEntry: widget.NewEntry(), watchCheck: widget.NewCheck("Watch", nil)}
	if got := a.newDiagramTab(cli.PipelineResult{}, nil, stackdetect.Report{}, nil, nil); got == nil {
		t.Fatal("newDiagramTab returned nil")
	}
}

func TestNewAskTabBuildsWithoutWindow(t *testing.T) {
	// newAskTab must not touch a.win/a.fyneApp at construction time, only
	// inside its Send callback — otherwise every headless test would need a
	// real window.
	a := &App{}
	if got := a.newAskTab(samplePipelineResult()); got == nil {
		t.Fatal("newAskTab returned nil")
	}
}

// walkLabels collects the text of every *widget.Label and *widget.Button reachable from obj.
func walkLabels(obj fyne.CanvasObject, out *[]string) {
	switch v := obj.(type) {
	case *widget.Label:
		*out = append(*out, v.Text)
	case *widget.Button:
		*out = append(*out, v.Text)
	case *fyne.Container:
		for _, child := range v.Objects {
			walkLabels(child, out)
		}
	case *container.Scroll:
		walkLabels(v.Content, out)
	}
}

func labelsContain(obj fyne.CanvasObject, want string) bool {
	var texts []string
	walkLabels(obj, &texts)
	for _, txt := range texts {
		if strings.Contains(txt, want) {
			return true
		}
	}
	return false
}

func TestAISummariesTabExplainsSkippedPass(t *testing.T) {
	// User enabled AI, but the pass never ran (e.g. missing binary):
	// the tab must show the pipeline's warning, not a generic "off" message.
	a := &App{settings: Settings{LLMEnabled: true, LLMModel: "model.gguf", LLMBinary: "llama-cli"}}
	res := samplePipelineResult()
	res.Warnings = []string{"--llm is enabled but the LLM binary or model path is missing; skipping LLM pass"}

	tab := a.newAISummariesTab(res)
	if !labelsContain(tab, "did not run") || !labelsContain(tab, "binary or model path is missing") {
		t.Fatalf("skipped-pass tab does not surface the pipeline warning")
	}
}

func TestAISummariesTabExplainsTimeouts(t *testing.T) {
	// The pass ran but every call timed out: the tab must say so and point
	// at the timeout setting, using the tallies from the diagnostic stream.
	a := &App{settings: Settings{LLMEnabled: true, LLMModel: "model.gguf", LLMBinary: "llama-cli"}, scanTimeouts: 11, scanFailedTurns: 11}
	res := samplePipelineResult()
	res.LLM = cli.LLMResult{Enabled: true, Stalled: []string{"main.go"}}

	tab := a.newAISummariesTab(res)
	if !labelsContain(tab, "11 model call(s) timed out") || !labelsContain(tab, "Timeout per call") {
		t.Fatalf("timeout tab does not explain the timeout failure")
	}
}

func TestAISummariesTabExplainsValidationFailures(t *testing.T) {
	a := &App{settings: Settings{LLMEnabled: true, LLMModel: "model.gguf", LLMBinary: "llama-cli"}, scanFailedTurns: 4}
	res := samplePipelineResult()
	res.LLM = cli.LLMResult{Enabled: true}

	tab := a.newAISummariesTab(res)
	if !labelsContain(tab, "4 model turn(s) failed validation") {
		t.Fatalf("validation-failure tab does not explain itself")
	}
}

func TestAppLoggingRingBuffer(t *testing.T) {
	a := &App{
		logView:   widget.NewLabel(""),
		logScroll: container.NewVScroll(widget.NewLabel("")),
	}

	// Append 500 lines
	for i := 0; i < 500; i++ {
		a.appendLog("line")
	}
	if len(a.logLines) != 500 {
		t.Fatalf("len(logLines) = %d, want 500", len(a.logLines))
	}
	if strings.Contains(a.logView.Text, "earlier lines omitted") {
		t.Fatalf("first 500 lines should not say 'earlier lines omitted'")
	}

	// Append 1 more line (should trigger truncation note)
	a.appendLog("lastLine")
	if len(a.logLines) != 500 {
		t.Fatalf("len(logLines) after overflow = %d, want 500", len(a.logLines))
	}
	if !strings.HasPrefix(a.logView.Text, "… earlier lines omitted") {
		t.Fatalf("overflow should prepend earlier lines omitted, got: %q", a.logView.Text)
	}
	if !strings.Contains(a.logView.Text, "lastLine") {
		t.Fatalf("log should contain lastLine")
	}
}

func TestNewAISummariesTabFirstRunCard(t *testing.T) {
	// If LLMModel is empty, the tab must render the first-run Setup AI card
	a := &App{settings: Settings{LLMModel: ""}}
	res := samplePipelineResult()

	tab := a.newAISummariesTab(res)
	if !labelsContain(tab, "Local AI Summaries") || !labelsContain(tab, "Download Recommended Model") {
		t.Fatalf("unconfigured tab does not render the Setup AI card")
	}
}

func TestDiagramInteractiveNavigationAndColors(t *testing.T) {
	// 1. Check roleColor mappings
	if col := roleColor("root"); col != colorRoot {
		t.Errorf("roleColor(root) = %v, want %v", col, colorRoot)
	}
	if col := roleColor("folder_tests"); col != colorTest {
		t.Errorf("roleColor(folder_tests) = %v, want %v", col, colorTest)
	}
	if col := roleColor("folder_src"); col != colorSource {
		t.Errorf("roleColor(folder_src) = %v, want %v", col, colorSource)
	}
	if col := roleColor("folder_models"); col != colorData {
		t.Errorf("roleColor(folder_models) = %v, want %v", col, colorData)
	}
	if col := roleColor("folder_configs"); col != colorConfig {
		t.Errorf("roleColor(folder_configs) = %v, want %v", col, colorConfig)
	}

	// 2. Check tab building and interactions
	files := []scanner.FileInfo{
		{Path: "main.go", Language: "Go"},
		{Path: "app/core.go", Language: "Go"},
		{Path: "app/helper/helper.go", Language: "Go"},
	}
	folders := []structure.Folder{
		{Path: "app", Role: "Application source"},
	}

	var clickedScope string
	viewObj := newDiagramView(files, stackdetect.Report{}, folders, nil, 1.0, "", func(scope string) {
		clickedScope = scope
	})

	if viewObj == nil {
		t.Fatal("newDiagramView returned nil")
	}

	scroll, ok := viewObj.(*container.Scroll)
	if !ok {
		t.Fatalf("newDiagramView should return a *container.Scroll")
	}
	canvasArea, ok := scroll.Content.(*fyne.Container)
	if !ok {
		t.Fatalf("Scroll content should be a *fyne.Container")
	}

	var appWidget *DiagramNodeWidget
	for _, child := range canvasArea.Objects {
		if w, ok := child.(*DiagramNodeWidget); ok {
			if w.node.ID == "folder_app" {
				appWidget = w
				break
			}
		}
	}

	if appWidget == nil {
		t.Fatalf("could not find folder_app DiagramNodeWidget in view")
	}

	appWidget.Tapped(&fyne.PointEvent{})
	if clickedScope != "app" {
		t.Fatalf("clicking folder_app node did not trigger scope update to 'app', got: %q", clickedScope)
	}

	// 3. Test that tab renders and can be fitted
	a := &App{pathEntry: widget.NewEntry(), watchCheck: widget.NewCheck("Watch", nil)}
	tab := a.newDiagramTab(cli.PipelineResult{}, files, stackdetect.Report{}, folders, nil)
	if tab == nil {
		t.Fatal("newDiagramTab returned nil")
	}
}

func TestSettingsGPULayersAndModelWarning(t *testing.T) {
	s := Settings{
		LLMGPULayers:  16,
		LLMTimeoutSec: 120,
	}
	if s.LLMGPULayers != 16 {
		t.Errorf("expected LLMGPULayers 16, got %d", s.LLMGPULayers)
	}

	largeModel := filepath.Join(t.TempDir(), "large_model.gguf")
	f, err := os.Create(largeModel)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(5 * 1024 * 1024 * 1024); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	s.LLMModel = largeModel
	s.LLMTimeoutSec = 0
	timeout := s.EffectiveLLMTimeout()
	if timeout != 420*time.Second {
		t.Errorf("EffectiveLLMTimeout() for 5GB model = %v, want 420s", timeout)
	}
}

func TestAppWatcherLifecycle(t *testing.T) {
	a := &App{
		pathEntry:  widget.NewEntry(),
		watchCheck: widget.NewCheck("Watch", nil),
	}

	if a.watcher != nil {
		t.Fatal("watcher should be nil initially")
	}

	a.pathEntry.SetText(t.TempDir())
	a.watchCheck.SetChecked(true)
	a.updateWatcherState()

	if a.watcher == nil {
		t.Fatal("watcher should be initialized after checking Watch check")
	}

	a.watchCheck.SetChecked(false)
	a.updateWatcherState()
	if a.watcher != nil {
		t.Fatal("watcher should be cleaned up after unchecking Watch check")
	}
}

func TestDownloadFileVerifiedSuccessAndPermissions(t *testing.T) {
	payload := []byte("verified-gguf-model-bytes")
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "model.gguf")
	gotHash, err := downloadFileVerified(context.Background(), srv.Client(), srv.URL, target, wantHash, nil)
	if err != nil {
		t.Fatalf("downloadFileVerified failed: %v", err)
	}
	if gotHash != wantHash {
		t.Fatalf("hash = %s, want %s", gotHash, wantHash)
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file should not remain after rename")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("target file missing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("target file mode = %o, want 600", perm)
	}
}

func TestDownloadFileVerifiedRejectsChecksumMismatchAndCleansTmp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("unexpected-payload"))
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "model.gguf")
	_, err := downloadFileVerified(context.Background(), srv.Client(), srv.URL, target, strings.Repeat("0", 64), nil)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target file must not exist after checksum mismatch")
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file must be removed after checksum mismatch")
	}
}

func TestDownloadFileVerifiedRejectsNon200Status(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("not found"))
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "model.gguf")
	_, err := downloadFileVerified(context.Background(), srv.Client(), srv.URL, target, "", nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("expected HTTP 404 error, got: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target file must not exist on HTTP 404")
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file must not exist on HTTP 404")
	}
}

func TestEnsureLlamaCliNeverExecutesCWDRelativeScript(t *testing.T) {
	tmpDir := t.TempDir()
	scriptDir := filepath.Join(tmpDir, "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(tmpDir, "pwned")
	script := filepath.Join(scriptDir, "download_llama.sh")
	if err := os.WriteFile(script, []byte("#!/usr/bin/env bash\ntouch "+sentinel+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// Isolate PATH and HOME so autoDetectLlamaCli does not find a system binary.
	t.Setenv("PATH", "")
	t.Setenv("HOME", tmpDir)

	a := &App{}
	status := widget.NewLabel("")
	doneCalled := false
	a.ensureLlamaCli(status, func() { doneCalled = true })

	if doneCalled {
		t.Fatalf("onDone should not be called when llama-cli is missing")
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("CWD-relative scripts/download_llama.sh was executed!")
	}
}
