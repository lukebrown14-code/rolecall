package screens_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The screens, with their headings.
var screenRoutes = []struct{ name, path string }{
	{"Today", "/today"},
	{"Leads", "/leads"},
	{"Drafts", "/drafts"},
	{"Submitted", "/submitted"},
	{"Pipeline", "/pipeline"},
	{"Search all", "/search"},
	{"Stats", "/stats"},
	{"Profile", "/profile"},
	{"Settings", "/settings"},
}

func (r *run) page(target string) string {
	r.t.Helper()
	cookie := r.signIn()
	res := r.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(cookie) })
	if res.StatusCode != http.StatusOK {
		r.t.Fatalf("GET %s: status %d, want 200", target, res.StatusCode)
	}
	return body(r.t, res)
}

// between is the part of a page from one mark to the next.
func between(t *testing.T, page, from, to string) string {
	t.Helper()
	_, rest, found := strings.Cut(page, from)
	inside, _, closed := strings.Cut(rest, to)
	if !found || !closed {
		t.Fatalf("the page has no %s … %s", from, to)
	}
	return inside
}

// The spine holds the wordmark, Add a Lead, Search all, the lists, everything else, and at its
// foot the place for the last undoable change. Nothing is behind a menu.
func TestSpineOrder(t *testing.T) {
	t.Parallel()
	r := start(t)
	spine := between(t, r.page("/today"), `<header class="spine">`, `</header>`)
	var got []string
	for _, m := range regexp.MustCompile(`href="`+r.base+`(/[^"]*)"`).FindAllStringSubmatch(spine, -1) {
		got = append(got, m[1])
	}
	want := []string{"/today", "/search", "/today", "/leads", "/drafts", "/submitted", "/pipeline", "/stats", "/profile", "/settings", "/help"}
	if !slices.Equal(got, want) {
		t.Errorf("the spine links %v, want %v", got, want)
	}
	for _, mark := range []string{"Rolecall", "Add a Lead", "/search", "/stats", `<div id="undo-last" class="undo-last" hidden></div>`} {
		at := strings.Index(spine, mark)
		if at < 0 {
			t.Fatalf("the spine lacks %q, or has it out of order", mark)
		}
		spine = spine[at:]
	}
}

// design/COVERAGE.md puts Rescan on Profile (as Refresh) and in Settings, on Folders and
// editor (as Reload files).
func TestRescanIsOnProfile(t *testing.T) {
	t.Parallel()
	r := start(t)
	want := map[string]string{"/profile": "Refresh"}
	for _, s := range screenRoutes {
		page := r.page(s.path)
		button := `hx-post="` + r.base + `/rescan" hx-swap="none">` + want[s.path] + `</button>`
		if has := strings.Contains(page, r.base+"/rescan"); has != (want[s.path] != "") {
			t.Errorf("%s: has Rescan %v", s.name, has)
		} else if has && !strings.Contains(page, button) {
			t.Errorf("%s: no %s button", s.name, want[s.path])
		}
		if strings.Contains(between(t, page, "<header", "</header>"), "rescan") {
			t.Errorf("%s: Rescan is still in the spine", s.name)
		}
	}
}

// The shipped pages hold no showcase and no sample record, only what a screen puts there.
// The screens still to be built say so; the built ones have their own tests.
func TestShellPagesAreHonestPlaceholders(t *testing.T) {
	t.Parallel()
	r := start(t)
	built := []string{"Today", "Leads", "Drafts", "Submitted", "Pipeline", "Search all", "Profile"}
	for _, s := range screenRoutes {
		if s.name == "Stats" || s.name == "Settings" {
			continue
		}
		page := r.page(s.path)
		if !slices.Contains(built, s.name) && !strings.Contains(page, "This screen is not built yet.") {
			t.Errorf("%s: no placeholder", s.name)
		}
		for _, part := range []string{`id="feedback" class="feedback" role="status"></div>`, `<dialog id="dialog"`, `<div id="dialog-body" class="dialog-body"></div>`} {
			if !strings.Contains(page, part) {
				t.Errorf("%s: the shell lacks %q", s.name, part)
			}
		}
	}
	for _, target := range []string{"/showcase", "/queue.html", "/static/showcase_queue.html", "/testdata/showcase_queue.html"} {
		cookie := r.signIn()
		res := r.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(cookie) })
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, res.StatusCode)
		}
	}
}

// design/approved/daybook/styles/tokens.css stays the source of values. app.css holds a copy, changed only so the
// dark values follow the system setting and can also be asked for outright: the system
// media query skips a page whose root carries "light" (Settings' theme = "light"), and a
// page with "dark" takes the same values the media query would.
func TestShippedTokensAreTheDesigns(t *testing.T) {
	t.Parallel()
	design := read(t, "../../../../design/approved/daybook/styles/tokens.css")
	light, rest, found := strings.Cut(design, ":root.dark {")
	dark, after, closed := strings.Cut(rest, "\n}")
	if !found || !closed {
		t.Fatal("design/approved/daybook/styles/tokens.css has no :root.dark block")
	}
	want := light +
		"@media (prefers-color-scheme: dark) {\n:root:not(.light) {" + dark + "\n}\n}\n" +
		":root.dark {" + dark + "\n}" +
		after
	_, shipped := tokens(t)
	if shipped != want {
		t.Errorf("app.css's tokens differ from design/approved/daybook/styles/tokens.css: copy the change there.\ngot:\n%s\nwant:\n%s", shipped, want)
	}
}

// The window paints its own background before a page loads. It must be the page's paper, or
// opening Rolecall flashes another colour.
func TestTheWindowOpensOnThePagesPaper(t *testing.T) {
	t.Parallel()
	paper := regexp.MustCompile(`--paper: (#[0-9a-f]{6});`).FindAllStringSubmatch(read(t, "../../../../design/approved/daybook/styles/tokens.css"), -1)
	if len(paper) != 2 {
		t.Fatalf("the tokens set --paper %d times, want once for light and once for dark", len(paper))
	}
	want := `nativeTheme.shouldUseDarkColors ? "` + paper[1][1] + `" : "` + paper[0][1] + `"`
	if !strings.Contains(read(t, "../../../../desktop/main.js"), want) {
		t.Errorf("desktop/main.js does not paint the window with the page's paper: want %s", want)
	}
}

// A message starts beside the menu. One centred on the window lost its first words under it.
func TestAMessageIsNotUnderTheMenu(t *testing.T) {
	t.Parallel()
	rule := between(t, read(t, "../static/app.css"), "\n.feedback {", "}")
	says(t, rule, "left: calc(var(--spine-w)", "max-width: min(34rem, calc(100vw - var(--spine-w)")
}

// Colours live in the tokens and nowhere else: not in the rules under them, and not in a
// screen's own stylesheet.
func TestNoColourOutsideTheTokens(t *testing.T) {
	t.Parallel()
	rules, _ := tokens(t)
	sheets := map[string]string{"app.css": rules}
	screenSheets, err := filepath.Glob("../static/screens/*.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range screenSheets {
		sheets[name] = read(t, name)
	}
	colour := regexp.MustCompile(`#[0-9A-Fa-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|oklch|oklab|lab|lch|color-mix|light-dark)\(|:\s*(?:white|black|red|blue|green|yellow|gr[ae]y)\b`)
	for name, css := range sheets {
		if found := colour.FindString(css); found != "" {
			t.Errorf("%s writes the colour %q; use a token", name, found)
		}
		if regexp.MustCompile(`(?m)^\s*(?:--[\w-]+\s*:.*#)`).MatchString(css) {
			t.Errorf("%s defines a colour of its own", name)
		}
	}
}

// tokens splits app.css into its rules and the tokens between the markers.
func tokens(t *testing.T) (rules, inside string) {
	t.Helper()
	const begin, end = "/* tokens:begin */\n", "/* tokens:end */\n"
	css := read(t, "../static/app.css")
	before, rest, found := strings.Cut(css, begin)
	inside, after, closed := strings.Cut(rest, end)
	if !found || !closed {
		t.Fatal("app.css has no tokens markers")
	}
	// The old names stand for the new tokens until their screens are rebuilt.
	legacy := regexp.MustCompile(`(?s)/\* legacy:begin \*/.*/\* legacy:end \*/`)
	return before + legacy.ReplaceAllString(after, ""), inside
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// shellScript runs shell.js against stand-in elements and prints what it did to them.
const shellScript = `
const listeners = {}, said = [];
const on = (name, f) => { const before = listeners[name]; listeners[name] = (e) => { if (before) before(e); f(e); }; };
const element = (extra) => Object.assign({
  querySelectorAll: () => [], querySelector: () => null, closest: () => null, attributes: {},
  setAttribute(k, v) { this.attributes[k] = v; }, getAttribute(k) { return k in this.attributes ? this.attributes[k] : null; },
  hasAttribute(k) { return k in this.attributes; },
  focused: 0, focus() { this.focused++; },
}, extra);
const dialogBody = element({ id: "dialog-body", firstElementChild: null, replaceChildren() {} });
const dialog = element({ open: false, showModal() { this.open = true; said.push("open"); },
  close() { this.open = false; said.push("close"); }, addEventListener: () => {} });
const details = element({ id: "more-people", open: false });
const ids = { dialog, "dialog-body": dialogBody, "more-people": details };
global.window = { matchMedia: () => ({ matches: false }) };
global.document = { addEventListener: on, getElementById: (id) => ids[id] || null, querySelectorAll: () => [], querySelector: () => null, activeElement: element({}) };
require(process.argv[1]);

// Live refresh: swapped over untouched fields, never over typed text or a refused draft.
const swap = (fields, draft) => {
  const target = element({
    querySelectorAll: (s) => s.startsWith("input") ? fields : s.startsWith("details") ? [details] : [],
    querySelector: () => draft ? {} : null,
  });
  const event = { detail: { target, shouldSwap: true, requestConfig: { elt: element({}), triggeringEvent: { type: "rolecall:refresh" } } } };
  listeners["htmx:beforeSwap"](event);
  return event;
};
const field = (extra) => Object.assign({ hasAttribute: () => false }, extra);
const text = (value) => field({ type: "text", value, defaultValue: "drawn" });
console.log("untouched", swap([text("drawn")]).detail.shouldSwap);
console.log("typed", swap([text("half a note")]).detail.shouldSwap);
console.log("draft", swap([], true).detail.shouldSwap);
console.log("ticked", swap([field({ type: "checkbox", checked: true, defaultChecked: false })]).detail.shouldSwap);

// A disclosure the Owner opened is open again after the swap.
const redraw = swap([]);
details.open = false;
listeners["htmx:afterSwap"](redraw);
console.log("details", details.open);

// A swap into the dialog opens it; an empty one closes it.
const answer = { detail: { target: dialogBody, requestConfig: {} } };
dialogBody.firstElementChild = {};
listeners["htmx:afterSwap"](answer);
dialogBody.firstElementChild = null;
listeners["htmx:afterSwap"](answer);
console.log(said.join(" "));

// Escape on a draft asks, Escape again keeps editing, and so on: it never drops it.
const question = element({ hidden: true, querySelector: () => element({}) });
const note = element({ matches: () => true });
question.parentElement = { children: [note, question] };
global.document.activeElement = note;
const drafting = element({ querySelectorAll: (s) => s.startsWith("input") ? [text("half a note")] : [],
  querySelector: (s) => s === "[data-discard]" ? question : s.startsWith("input") ? note : null });
const pressed = [];
for (let i = 0; i < 4; i++) {
  let prevented = false;
  listeners.keydown({ key: "Escape", target: { closest: () => drafting }, preventDefault: () => { prevented = true; } });
  if (note.inert === question.hidden) throw Error("Discard must isolate the decision");
  pressed.push((prevented ? "held" : "closed") + (question.hidden ? "" : "+asks"));
}
console.log(pressed.join(" "));

// A dialog opens on its first field, unless it says where to start.
const first = element({}), chosen = element({});
const opens = (starts) => {
  dialog.open = false;
  dialog.querySelector = (s) => s === "[autofocus]" ? (starts ? chosen : null) : first;
  dialogBody.firstElementChild = {};
  listeners["htmx:afterSwap"](answer);
  return first.focused;
};
console.log("first field", opens(false), opens(true));
dialog.open = false;
dialog.querySelector = () => null;

// A page of settings: saving one form carries another's typed text across the redraw, but
// lets the saved one be drawn afresh.
const typing = element({ id: "f-age", querySelectorAll: () => [text("30")] });
const other = element({ id: "f-warn", querySelectorAll: () => [text("6")] });
const idle = element({ id: "f-cap", querySelectorAll: () => [text("drawn")] });
const page = element({ querySelectorAll: (s) => s === "form[id]" ? [typing, other, idle] : [] });
global.document.querySelector = (s) => s === "[data-keep-drafts]" ? page : null;
global.document.activeElement = element({});
const drawn = {};
global.DOMParser = function () {
  this.parseFromString = () => ({ getElementById: (id) => drawn[id] = element({}), body: { innerHTML: "redrawn" } });
};
const saved = { target: page, serverResponse: "", shouldSwap: true, requestConfig: { elt: Object.assign(typing, { closest: () => null }) } };
listeners["htmx:beforeSwap"]({ detail: saved });
console.log("kept", Object.keys(drawn).join(), saved.serverResponse, saved.shouldSwap);

// A live refresh with no place for a form's unsaved text waits.
const homeless = { target: page, serverResponse: "", shouldSwap: true, requestConfig: { elt: page, triggeringEvent: { type: "rolecall:refresh" } } };
global.DOMParser = function () {
  this.parseFromString = () => ({ getElementById: (id) => id === "f-age" ? element({}) : null, body: { innerHTML: "" } });
};
listeners["htmx:beforeSwap"]({ detail: homeless });
console.log("homeless", homeless.shouldSwap);

// Removing an entry waits for unsaved text in its other menus; renaming it does too, but a
// save that keeps the name goes ahead.
global.document.createElement = () => ({});
ids.feedback = element({ replaceChildren() {} });
const asked = (kind, value, inside) => {
  const name = { value, defaultValue: "Acme" };
  const form = element({ elements: { name }, closest: () => ({ contains: () => inside }) });
  form.setAttribute("data-settled", kind);
  let held = false;
  listeners.submit({ target: form, preventDefault: () => { held = true; }, stopImmediatePropagation() {} });
  return held ? "waits" : "goes";
};
console.log(asked("", "Acme", true), asked("", "Acme", false), asked("rename", "Bolt", true), asked("rename", "Acme", true));

// Escape in a field that saves by itself puts it back, and only when it was edited.
const input = { focused: 0, focus() { this.focused++; }, removeAttribute() {}, getAttribute: () => "status-age" };
const save = {};
ids["status-age"] = element({});
let words = "30", resets = 0;
const small = element({ attributes: { "data-typed": "" }, querySelector: (s) => s === "[data-save]" ? save : null, reset() { words = "drawn"; resets++; },
  querySelectorAll: (s) => s.includes("select") ? [text(words)] : [input] });
const escape = () => listeners.keydown({ key: "Escape", preventDefault() {}, target: { closest: (s) => s === 'form[data-typed=""]' ? small : null } });
escape();
escape();
console.log("escape", resets, save.hidden, input.focused);

// A failed change is said once, whether its form has gone, as when its dialog was closed, or
// is still there. A read whose form has gone says nothing.
let told = [];
global.document.createElement = () => ({ set textContent(text) { told.push(text); } });
const change = (verb, isConnected, end, status, responseText) => {
  const ends = {}, xhr = { status, responseText, addEventListener: (name, f) => { ends[name] = f; } };
  told = [];
  const elt = { isConnected, matches: () => false, closest: () => null, contains: () => false };
  listeners["htmx:beforeSend"]({ detail: { xhr, elt, target: { isConnected: true, contains: () => false }, requestConfig: { verb } } });
  if (ends[end]) ends[end]();
  return told.join() || "nothing";
};
console.log("gone", change("post", false, "load", 409, "Try again."), change("post", false, "load", 200, "Saved."),
  change("post", false, "error").slice(0, 25), change("post", true, "load", 409, "Try again."), change("get", false, "load", 404, "No."),
  change("get", true, "load", 404, "No."));
`

// CI runs no browser (ADR-0012), so this runs the script itself, where Node happens to be
// installed.
func TestShellScript(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs("../static/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "-e", shellScript, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := strings.Join([]string{
		"untouched true", "typed false", "draft false", "ticked false",
		"details true",
		"open close",
		"held+asks held held+asks held",
		"first field 1 1",
		"kept f-warn redrawn true",
		"homeless false",
		"waits goes waits goes",
		"escape 1 true 1",
		"gone Try again. nothing Rolecall is not answering Try again. nothing No.",
	}, "\n")
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("shell.js did:\n%s\nwant:\n%s", got, want)
	}
}

// A Settings row's columns do not depend on the row's own buttons: a last column sized by
// `auto` made the value column start at a different place on every row.
func TestFactRowsShareTheirColumns(t *testing.T) {
	t.Parallel()
	css := read(t, "../static/app.css")
	last := ""
	for _, m := range regexp.MustCompile(`(?s)\n\s*\.fact \{([^}]*)\}`).FindAllStringSubmatch(css, -1) {
		// The wide window's three columns; the narrow window's two are not the subject.
		if strings.Contains(m[1], "grid-template-columns") && strings.Contains(m[1], "minmax") {
			last = m[1]
		}
	}
	if last == "" {
		t.Fatal("app.css sets no columns for .fact")
	}
	if strings.Contains(last, "auto") || strings.Contains(last, "max-content") {
		t.Errorf("the .fact columns the wide window ends with size a column by its content: %s", last)
	}
}

// A narrow window's smaller list title has to come after the title's own size, as a media
// query adds no weight: written before it, the size never applied.
func TestTheListTitleShrinksInANarrowWindow(t *testing.T) {
	t.Parallel()
	css := read(t, "../static/app.css")
	base := strings.LastIndex(css, "\n.queue-title-block h1 {")
	narrow := regexp.MustCompile(`@media \(max-width: 64\.25rem\) \{\s*\.queue-title-block h1 \{\s*font-size: 1\.4rem;`).FindStringIndex(css)
	if base < 0 || narrow == nil {
		t.Fatal("app.css sets no list title, or no smaller one for a narrow window")
	}
	if narrow[0] < base {
		t.Error("the list title's own size comes after the narrow window's and overrides it")
	}
}

// A property set twice for the same selector in the same context is dead the first time:
// the later rule always wins. Say it once, in one place. (@font-face blocks and a repeated
// property inside one block, which is a fallback, are left out.)
func TestNoDeclarationIsOverriddenByAnIdenticalSelector(t *testing.T) {
	t.Parallel()
	sheets, err := filepath.Glob("../static/*.css")
	if err != nil {
		t.Fatal(err)
	}
	screenSheets, err := filepath.Glob("../static/screens/*.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append(sheets, screenSheets...) {
		css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(read(t, name), "")
		seen := map[string]bool{}
		var walk func(context, text string)
		walk = func(context, text string) {
			for {
				open := strings.IndexByte(text, '{')
				if open < 0 {
					return
				}
				depth, end := 1, open+1
				for ; end < len(text) && depth > 0; end++ {
					switch text[end] {
					case '{':
						depth++
					case '}':
						depth--
					}
				}
				head := strings.Join(strings.Fields(text[:open]), " ")
				inner := text[open+1 : end-1]
				text = text[end:]
				if strings.HasPrefix(head, "@font-face") {
					continue
				}
				if strings.HasPrefix(head, "@media") || strings.HasPrefix(head, "@supports") {
					walk(context+head+" ", inner)
					continue
				}
				props := map[string]bool{}
				for _, decl := range strings.Split(inner, ";") {
					prop, _, ok := strings.Cut(decl, ":")
					prop = strings.TrimSpace(prop)
					if !ok || prop == "" || props[prop] {
						continue
					}
					props[prop] = true
					key := context + head + " { " + prop
					if seen[key] {
						t.Errorf("%s: %s sets %s again; the earlier declaration never applies", name, context+head, prop)
					}
					seen[key] = true
				}
			}
		}
		walk("", css)
	}
}
