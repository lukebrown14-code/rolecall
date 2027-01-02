package screens

import (
	"bufio"
	"context"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	handoffPath  = "/handoff"
	handoffClear = handoffPath + "/clear"
	handoffEvent = "handoff"
)

var handoffScreen = screen{Name: "Send a task", Path: handoffPath}

var handoffTasks = [...]struct{ ID, Label, PromptPhrase string }{
	{"assess-fit", "Assess Fit", "assess my Fit"},
	{"draft-documents", "Draft Documents", "draft Documents"},
	{"prepare-interview", promptInterview, "prepare for an interview"},
	{"draft-follow-up", "Draft a follow-up", "draft a follow-up"},
}

// promptInterview is the task a briefing offers.
const promptInterview = "Prepare for an interview"

// usesAI reports an AI client that has connected, or can be sent a task. Without one a prompt is
// no use, so none is offered.
func (a *app) usesAI() bool {
	_, connected := a.workspace.LastClientConnection()
	return connected || a.handoffs.available()
}

type copyPrompt struct{ Label, Text string }

func promptsForApplication(id string) []copyPrompt {
	prompts := make([]copyPrompt, 0, len(handoffTasks))
	quoted := quotedID(id)
	for _, task := range handoffTasks {
		prompts = append(prompts, copyPrompt{
			Label: task.Label,
			Text:  "Use the Rolecall skill to " + task.PromptPhrase + " for Application " + quoted + ".",
		})
	}
	return prompts
}

// quotedID is id as a JSON string on one line, so a Track name with a quote or a line break
// cannot add words to the prompt. &, < and > stay readable.
func quotedID(id string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(id) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

type handoffRequest struct {
	Workspace   string `json:"workspace"`
	Application string `json:"application"`
	Task        string `json:"task"`
}

// handoffPhase is where a task has got to, as the words between the AI client and the task.
type handoffPhase string

const (
	handoffRunning  handoffPhase = "is working on"
	handoffAnswer   handoffPhase = "needs your answer on"
	handoffLogin    handoffPhase = "needs you to sign in for"
	handoffApproval handoffPhase = "needs your approval for"
	handoffFinished handoffPhase = "finished"
	handoffStopped  handoffPhase = "stopped during"
)

type handoffRun struct {
	version     uint64
	application string
	task        string // its label
	phase       handoffPhase
}

func (r handoffRun) active() bool {
	return r.phase != "" && r.phase != handoffFinished && r.phase != handoffStopped
}

// handoffs keeps one run in memory across every tab of this Desktop session.
type handoffs struct {
	adapter string
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	run     handoffRun
}

func newHandoffs(adapter string) *handoffs {
	ctx, cancel := context.WithCancel(context.Background())
	return &handoffs{adapter: adapter, ctx: ctx, cancel: cancel}
}

func (h *handoffs) available() bool {
	if !filepath.IsAbs(h.adapter) {
		return false
	}
	_, err := process.LookPath(h.adapter)
	return err == nil
}

func (h *handoffs) current() handoffRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.run
}

// clear puts away what a task that has ended says. A form drawn before it stays out of date.
func (h *handoffs) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.run.active() {
		h.run = handoffRun{version: h.run.version}
	}
}

type handoffStatus struct {
	Phase       handoffPhase
	Client      string // the AI client by name, when one has connected
	Task        string
	Active      bool
	Intervene   bool
	Interrupted bool
	Back        string
	Label       string
	Application string
}

func (a *app) handoffStatus() handoffStatus {
	r := a.handoffs.current()
	status := handoffStatus{
		Phase: r.phase, Client: "Your AI client", Task: r.task, Active: r.active(), Intervene: r.active() && r.phase != handoffRunning,
		Interrupted: r.phase == handoffStopped, Application: r.application,
	}
	if last, ok := a.workspace.LastClientConnection(); ok {
		status.Client = store.DisplayText(last.Name)
	}
	if application, ok := a.chosen(r.application); ok {
		status.Back = a.home(application).Href
		status.Label = name(r.application, application)
	}
	return status
}

func (a *app) handoffRoutes(r router) {
	t := a.parse("templates/handoff.html")
	r.get(handoffPath, func(w http.ResponseWriter, q *http.Request) { a.handoffPage(w, q, t) })
	r.get(handoffPath+"/status", func(w http.ResponseWriter, _ *http.Request) {
		draw(w, t, "handoff-status", a.handoffStatus())
	})
	r.post(handoffPath, a.startHandoff)
	r.post(handoffClear, func(w http.ResponseWriter, _ *http.Request) {
		a.handoffs.clear()
		a.hub.broadcast(event{name: handoffEvent, data: refreshData}) // every other tab
		draw(w, t, "handoff-status", a.handoffStatus())
	})
}

func (a *app) handoffPage(w http.ResponseWriter, q *http.Request, t *template.Template) {
	id := q.URL.Query().Get(paramApp)
	application, ok := a.chosen(id)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	id = a.id(application.Folder)
	run := a.handoffs.current()
	tasks := make([]struct{ ID, Label string }, 0, len(handoffTasks))
	for _, task := range handoffTasks {
		tasks = append(tasks, struct{ ID, Label string }{task.ID, task.Label})
	}
	a.render(w, t, handoffScreen, struct {
		Title, ID, Back, Action, Version string
		Available                        bool
		Tasks                            []struct{ ID, Label string }
	}{
		Title: name(id, application), ID: id, Back: a.home(application).Href,
		Action: a.dialogHref(handoffPath, id), Version: strconv.FormatUint(run.version, 10),
		Available: a.handoffs.available(), Tasks: tasks,
	})
}

func (a *app) startHandoff(w http.ResponseWriter, q *http.Request) {
	application, ok := a.chosen(q.URL.Query().Get(paramApp))
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	if err := q.ParseForm(); err != nil {
		http.Error(w, "Could not read the task.", http.StatusBadRequest)
		return
	}
	task := q.PostForm.Get("task")
	version, err := strconv.ParseUint(q.PostForm.Get("version"), 10, 64)
	label := handoffTaskLabel(task)
	if err != nil || label == "" {
		http.Error(w, "Choose a supported task.", http.StatusBadRequest)
		return
	}
	h := a.handoffs
	if !h.available() || h.ctx.Err() != nil {
		w.Header().Set("HX-Refresh", "true")
		http.Error(w, "Rolecall can’t start your AI client. Continue there yourself.", http.StatusServiceUnavailable)
		return
	}
	h.mu.Lock()
	if h.run.active() || version != h.run.version {
		h.mu.Unlock()
		w.Header().Set("HX-Refresh", "true")
		http.Error(w, "A newer task was sent.", http.StatusConflict)
		return
	}
	id := a.id(application.Folder)
	h.run = handoffRun{version: version + 1, application: id, task: label, phase: handoffRunning}
	h.mu.Unlock()
	a.hub.broadcast(event{name: handoffEvent, data: refreshData})
	go a.runHandoff(handoffRequest{Workspace: a.workspace.Root(), Application: id, Task: task})
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusOK)
}

// handoffTaskLabel is the label of the task with that id, or "" when there is none.
func handoffTaskLabel(id string) string {
	for _, task := range handoffTasks {
		if task.ID == id {
			return task.Label
		}
	}
	return ""
}

func (a *app) runHandoff(request handoffRequest) {
	h := a.handoffs
	result := h.execute(request, func(phase handoffPhase) {
		h.mu.Lock()
		changed := h.run.phase != phase
		h.run.phase = phase
		h.mu.Unlock()
		if !changed {
			return
		}
		a.hub.broadcast(event{name: handoffEvent, data: refreshData})
	})
	h.mu.Lock()
	h.run.phase = result
	h.mu.Unlock()
	// Re-read committed results even if the job was interrupted or the Watcher missed a write.
	a.hub.broadcast(fullRefresh)
}

func (h *handoffs) execute(request handoffRequest, show func(handoffPhase)) handoffPhase {
	input, err := json.Marshal(request)
	if err != nil {
		return handoffStopped
	}
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	reader, writer := io.Pipe()

	done := make(chan error, 1)
	go func() {
		err := process.RunStreaming(ctx, process.Job{
			Name: h.adapter, Args: []string{"--rolecall-handoff-v1"},
			Dir: filepath.Dir(h.adapter), Stdin: string(input) + "\n",
		}, writer)
		_ = writer.Close()
		done <- err
	}()

	completed := readHandoffEvents(reader, show)
	interrupted := ctx.Err() != nil
	if !completed {
		cancel()
	}
	_ = reader.Close()
	if err := <-done; err != nil || !completed || interrupted {
		return handoffStopped
	}
	return handoffFinished
}

func readHandoffEvents(reader io.Reader, show func(handoffPhase)) bool {
	const (
		initialBufferBytes = 256
		maxEventBytes      = 4096
	)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, initialBufferBytes), maxEventBytes)
	completed := false
	for scanner.Scan() {
		var update struct {
			Event string `json:"event"`
		}
		if completed || json.Unmarshal(scanner.Bytes(), &update) != nil {
			return false
		}
		switch update.Event {
		case "running":
			show(handoffRunning)
		case "answer":
			show(handoffAnswer)
		case "login":
			show(handoffLogin)
		case "approval":
			show(handoffApproval)
		case "completed":
			completed = true
		default:
			return false
		}
	}
	return scanner.Err() == nil && completed
}
