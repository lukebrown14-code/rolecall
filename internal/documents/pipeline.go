package documents

// The Build itself: from the Profile and a Document's Markdown to a PDF
// in out/. Markdown goes through pandoc to Typst markup, into the Template, through
// typst to a PDF, and the PDF's text is checked before anything is published.

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Builder builds the Documents and CVs of one Workspace with the Plugin's Templates.
type Builder struct {
	Store  *store.Store
	Plugin string // the Plugin folder
	// Transport fetches the links the Documents share with the Profile; nil means
	// PublicTransport.
	Transport http.RoundTripper
	// Writers, when set, is the turn a Build takes with this process's other writers. It
	// holds it while it reads its inputs and again while it publishes, not while it runs
	// the gates, checks links or runs pandoc and typst, and publishes nothing if an input changed
	// in between. The Workspace lock, which keeps other programs out, is taken to publish with or
	// without Writers.
	Writers sync.Locker
}

// Options are the adjustments for a single Build.
type Options struct {
	SkipURLCheck     bool
	ResumePageTarget *int
	TemplatePreset   *string
}

// Result is what a Build did. On a failure it holds what was done before it.
type Result struct {
	Notes []string // the lines the Build reports, in order
	PDFs  []string // the PDFs published, as paths
	// MovedToDraft reports that the Build moved a Lead to Draft.
	MovedToDraft bool
}

// Kind says what sort of thing stopped a Build.
type Kind int

const (
	// GateFailed is a gate, a dead link or a Template that does not fit: the Owner's
	// files need a change.
	GateFailed Kind = iota + 1
	// ExternalFailed is a tool that is missing or failed, or a file that cannot be used.
	ExternalFailed
	// NotFound is an Application or CV that does not exist.
	NotFound
	// Invalid is a request that names nothing buildable.
	Invalid
	// Malformed is a meta.yml the store cannot read.
	Malformed
	// Changed is an input written while the Build ran; only a Build with Writers says so.
	Changed
)

// Failure is why a Build stopped. Message is the gate's own words, less a tool's own
// output, which Detail holds: it can quote the document it failed on.
type Failure struct {
	Kind            Kind
	Message, Detail string
	Err             error
}

func (f *Failure) Error() string {
	if f.Detail == "" {
		return f.Message
	}
	return f.Message + "\n" + f.Detail
}

func (f *Failure) Unwrap() error { return f.Err }

// The programs a Build runs. pdftotext and pdffonts are optional: without them the PDF's
// text is not checked.
const (
	pandoc    = "pandoc"
	typst     = "typst"
	pdftotext = "pdftotext"
	pdffonts  = "pdffonts"

	toolTimeout = 2 * time.Minute
	isWindows   = runtime.GOOS == "windows"

	// The scratch copies hold the Owner's details.
	scratchDirMode  os.FileMode = 0o700
	scratchFileMode os.FileMode = 0o600
)

// noNetwork points typst's downloads at a port nothing listens on. A Document or a
// Template can ask typst to import a package, which it would otherwise fetch.
var noNetwork = []string{
	"HTTP_PROXY=" + deadProxy, "HTTPS_PROXY=" + deadProxy, "ALL_PROXY=" + deadProxy, "NO_PROXY=",
	"http_proxy=" + deadProxy, "https_proxy=" + deadProxy, "all_proxy=" + deadProxy, "no_proxy=",
}

const deadProxy = "http://127.0.0.1:1"

// The Template files a Workspace may override in <workspace>/templates/.
const (
	brandTemplate  = "brand.typ"
	resumeTemplate = "resume.typ"
	letterTemplate = "cover-letter.typ"

	templatesDir = "templates"
	fontsDir     = "fonts"
)

var templateNames = store.TemplateNames

// document is one Markdown file to build.
type document struct {
	name, template, pdfName, text string
}

func (d document) letter() bool { return d.name == letterName }

// run is one Build: what it read once and passes to every step.
type run struct {
	Builder
	root, plugin     string // absolute
	gates            Gates
	contact          Contact
	resumePageTarget int
	templatePreset   string
	result           Result
	turn             *turn
	// inputs are the Workspace files the Build is made from, as it first found them, and
	// paths names them in that order.
	inputs map[string]input
	paths  []string
}

type input struct {
	data []byte
	err  error
}

// turn is a Build's hold on Builder.Writers; without a lock it does nothing.
type turn struct {
	lock sync.Locker
	held bool
}

func (t *turn) take() {
	if t.lock != nil && !t.held {
		t.lock.Lock()
		t.held = true
	}
}

func (t *turn) yield() {
	if t.held {
		t.lock.Unlock()
		t.held = false
	}
}

// file reads a Workspace file once, so every step of a Build sees the same bytes.
func (r *run) file(path string) ([]byte, error) {
	in, ok := r.inputs[path]
	if !ok {
		in.data, in.err = r.Store.ReadBuildFile(path)
		r.inputs[path] = in
		r.paths = append(r.paths, path)
	}
	return in.data, in.err
}

// publish runs write, which puts the PDFs in the Workspace through the Store it is given,
// while no other program can write there. With Writers it takes its turn first, and refuses
// when an input no longer reads as it did. A cancelled Build publishes nothing.
func (r *run) publish(ctx context.Context, write func(*store.Store) error) error {
	r.turn.take()
	err := r.Store.Exclusively(ctx, func(s *store.Store) error {
		if r.Writers != nil {
			if err := r.unchanged(); err != nil {
				return err
			}
		}
		return write(s)
	})
	var failure *Failure
	switch {
	case err == nil || errors.As(err, &failure):
		return err
	case store.Made(err):
		r.note("  warning  " + err.Error())
		return nil
	case ctx.Err() != nil:
		return cancelled(ctx)
	}
	return unusable(err)
}

// unchanged refuses when an input no longer reads as it did.
func (r *run) unchanged() error {
	facts, err := r.Store.DocumentEvidence()
	if err != nil {
		return unusable(err)
	}
	if facts != r.gates.Profile.Evidence {
		return &Failure{Kind: Changed, Message: "Profile evidence changed during the build. Check it and build again."}
	}
	for _, path := range r.paths {
		was := r.inputs[path]
		now, err := r.Store.ReadBuildFile(path)
		if bytes.Equal(now, was.data) && (err == nil) == (was.err == nil) {
			continue
		}
		name, relErr := filepath.Rel(r.root, path)
		if relErr != nil {
			name = path
		}
		return &Failure{Kind: Changed, Message: filepath.ToSlash(name) + " changed while this was being built, so nothing was published. " +
			"Check what it holds now, then build again if the PDF is still wanted"}
	}
	return nil
}

func cancelled(ctx context.Context) error {
	return &Failure{Kind: ExternalFailed, Message: "the build was cancelled before anything was published", Err: ctx.Err()}
}

func (r *run) note(lines ...string) { r.result.Notes = append(r.result.Notes, lines...) }

// start checks the tools and reads the Profile, which every gate and the headline share.
func (b Builder) start(opts Options) (*run, error) {
	for _, tool := range []string{pandoc, typst} {
		if _, err := process.LookPath(tool); err != nil {
			message := tool + " not found. Run: brew install pandoc typst poppler"
			if isWindows {
				message = tool + " not found. Run rolecall doctor for Windows setup instructions."
			}
			return nil, &Failure{Kind: ExternalFailed, Message: message}
		}
	}
	if b.Plugin == "" {
		return nil, &Failure{Kind: ExternalFailed, Message: "no Plugin set: the Templates come from it. Set plugin in config.toml."}
	}
	r := &run{Builder: b, inputs: map[string]input{}}
	var err error
	if r.root, err = store.Absolute(b.Store.Root()); err != nil {
		return nil, unusable(err)
	}
	if r.plugin, err = store.Absolute(b.Plugin); err != nil {
		return nil, unusable(err)
	}
	// The store parses workspace.json itself (Settings, ContactOmit); this records what
	// it held, for unchanged.
	_, _ = r.file(filepath.Join(r.root, "workspace.json"))
	settings, err := b.Store.Settings()
	if err != nil {
		return nil, unusable(err)
	}
	if settings.Err != nil {
		return nil, unusable(settings.Err)
	}
	r.resumePageTarget = settings.ResumePageTarget
	if opts.ResumePageTarget != nil {
		if err := store.CheckResumePageTarget(*opts.ResumePageTarget); err != nil {
			return nil, &Failure{Kind: Invalid, Message: err.Error()}
		}
		r.resumePageTarget = *opts.ResumePageTarget
	}
	r.templatePreset = settings.TemplatePreset
	if opts.TemplatePreset != nil {
		if err := store.CheckTemplatePreset(*opts.TemplatePreset); err != nil {
			return nil, &Failure{Kind: Invalid, Message: err.Error()}
		}
		r.templatePreset = *opts.TemplatePreset
	}
	if r.templatePreset != "" {
		r.note("  Template preset: " + r.templatePreset)
	}
	var profile Profile
	if profile.Evidence, err = b.Store.DocumentEvidence(); err != nil {
		return nil, unusable(err)
	}
	if profile.Master, err = r.read(filepath.Join(r.root, "profile", "master-profile.md")); err != nil {
		return nil, err
	}
	if profile.Projects, err = r.read(filepath.Join(r.root, "profile", "projects.md")); err != nil {
		return nil, err
	}
	if profile.Trusted, profile.Versioned, err = trustedLinks(b.Store); err != nil {
		return nil, unusable(err)
	}
	style, err := os.ReadFile(filepath.Join(r.plugin, "styles", "au.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, unusable(err)
	}
	r.gates = Gates{Profile: profile, Limits: LimitsFrom(settings), Style: string(style)}
	r.contact = profile.Contact()
	if err := r.contact.Check(); err != nil {
		return nil, gateFailed(err)
	}
	return r, nil
}

// halfPublished is err from publishing a Cover letter PDF once the Resume's is in place.
func halfPublished(err error, resumeUpdated bool) error {
	if resumeUpdated {
		err = &store.UnfinishedError{Detail: "the Resume PDF was replaced, but the Cover letter PDF could not be", Next: "Build again", Cause: err}
	}
	return unusable(err)
}

func unusable(err error) error {
	return &Failure{Kind: ExternalFailed, Message: err.Error(), Err: err}
}

func gateFailed(err error) error {
	return &Failure{Kind: GateFailed, Message: err.Error(), Err: err}
}

// lookup reads a Workspace file as Python's read_text does; ok is false when there is none.
func (r *run) lookup(path string) (text string, ok bool, err error) {
	b, err := r.file(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, unusable(err)
	}
	if !utf8.Valid(b) {
		return "", false, &Failure{Kind: ExternalFailed, Message: path + " is not UTF-8 text"}
	}
	return universalNewlines(string(b)), true, nil
}

// read is lookup where a missing file is empty text.
func (r *run) read(path string) (string, error) {
	text, _, err := r.lookup(path)
	return text, err
}

// build runs steps on a new run, which starts with the turn taken.
func (b Builder) build(ctx context.Context, opts Options, steps func(*run) error) (Result, error) {
	held := &turn{lock: b.Writers}
	held.take()
	defer held.yield()
	if ctx.Err() != nil {
		return Result{}, cancelled(ctx)
	}
	r, err := b.start(opts)
	if err != nil {
		return Result{}, err
	}
	r.turn = held
	err = steps(r)
	return r.result, err
}

// Application builds the Resume and Cover letter of the Application in folder into its
// out/, and moves a Lead to Draft. Nothing is published unless every Document passes.
func (b Builder) Application(ctx context.Context, folder string, opts Options) (Result, error) {
	return b.build(ctx, opts, func(r *run) error { return r.application(ctx, folder, opts) })
}

func (r *run) application(ctx context.Context, folder string, opts Options) error {
	in, err := r.readApplication(folder)
	if err != nil {
		return err
	}
	folder, a := in.folder, in.app
	company := companyTitlecase(a.Company)
	employer := strip(a.Company)
	omit, err := r.Store.ContactOmit(a.Track)
	if err != nil {
		return unusable(err)
	}
	// All is read. The gates take as long as the text is long, and the links and the
	// programs take seconds, so other writers get their turn meanwhile.
	r.turn.yield()
	headline := r.gates.Profile.Headline(a.Track)
	values := r.substitutions(headline, omit...)

	label := company
	if in.sharesCompany {
		label += " " + titlecase(a.Title)
	}
	documents, err := r.chooseDocuments(in, label)
	if err != nil {
		return err
	}
	if err := r.gateDocuments(ctx, documents, employer, headline, in.jd, opts); err != nil {
		return err
	}
	// Every PDF is made and checked before the first is published.
	pdfs := make([][]byte, len(documents))
	for i, d := range documents {
		if pdfs[i], err = r.compile(ctx, d, values); err != nil {
			return err
		}
	}
	if err := r.publishApplication(ctx, in, documents, pdfs); err != nil {
		return err
	}
	if r.result.MovedToDraft {
		r.note("\n  status: Lead -> Draft")
	}
	r.note("\nDone. " + strconv.Itoa(len(pdfs)) + " PDF(s) in " + filepath.Join(folder, "out") + "/")
	return nil
}

// applicationInputs is what a build of one Application reads before it yields its turn.
type applicationInputs struct {
	folder             string
	jd, resume, letter string
	app                *store.Application
	// sharesCompany: another Application past Lead is to the same company.
	sharesCompany bool
}

// readApplication reads the Application in folder and its Documents, refusing a folder
// that is not a readable Application.
func (r *run) readApplication(folder string) (applicationInputs, error) {
	var in applicationInputs
	folder, err := store.Absolute(folder)
	if err != nil {
		return in, unusable(err)
	}
	in.folder = folder
	jd, ok, err := r.lookup(filepath.Join(folder, "jd.md"))
	if err != nil {
		return in, err
	}
	if !ok {
		return in, &Failure{Kind: NotFound, Message: folder + " does not look like an Application folder (no jd.md)."}
	}
	in.jd = jd
	notApplication := &Failure{Kind: NotFound, Message: folder + " is not an Application (no meta.yml)."}
	if _, ok, err = r.lookup(filepath.Join(folder, "meta.yml")); err != nil {
		return in, err
	} else if !ok {
		return in, notApplication
	}
	if in.resume, err = r.read(filepath.Join(folder, resumeName)); err != nil {
		return in, err
	}
	if in.letter, err = r.read(filepath.Join(folder, letterName)); err != nil {
		return in, err
	}
	a, err := r.Store.Rescan(folder)
	if err != nil {
		return in, unusable(err)
	}
	if a == nil {
		return in, notApplication
	}
	if a.Malformed != nil {
		return in, &Failure{Kind: Malformed, Message: "\n  the Application record is malformed and was not touched:\n  " + a.Malformed.Error()}
	}
	in.app = a
	if in.sharesCompany, err = r.sharesCompany(a); err != nil {
		return in, unusable(err)
	}
	return in, nil
}

// sharesCompany reports that another Application past Lead is to a's company, so the
// company alone would give both the same PDF names.
func (r *run) sharesCompany(a *store.Application) (bool, error) {
	all, err := r.Store.Scan()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(all, func(o store.Application) bool {
		return o.Folder != a.Folder && o.Malformed == nil && o.Status != store.StatusLead &&
			strings.EqualFold(titlecase(o.Company), titlecase(a.Company))
	}), nil
}

// chooseDocuments is the Documents to build, noting each one skipped and why. label names
// the employer in the PDFs' names.
func (r *run) chooseDocuments(in applicationInputs, label string) ([]document, error) {
	a := in.app
	unclear := a.CoverLetterRequirement == store.LetterUnclear
	if err := CheckLetterPresent(in.letter, unclear || a.ResumeOnly || a.CoverLetterPDFReady()); err != nil {
		return nil, gateFailed(err)
	}
	var documents []document
	for _, d := range []document{
		{resumeName, resumeTemplate, resumePDF(label), in.resume},
		{letterName, letterTemplate, letterPDF(label), in.letter},
	} {
		if skip := skipReason(d, a); skip != "" {
			r.note(skip)
			continue
		}
		if isWindows {
			d.pdfName = store.WindowsPDFName(d.pdfName)
		}
		documents = append(documents, d)
	}
	if len(documents) == 0 {
		return nil, &Failure{Kind: GateFailed, Message: "\nNothing built. Write resume.md and cover-letter.md first."}
	}
	return documents, nil
}

// skipReason is the note for a Document a build leaves out, or "" to build it.
func skipReason(d document, a *store.Application) string {
	switch {
	case d.letter() && a.CoverLetterRequirement == store.LetterUnclear:
		return "  skip  cover-letter.md (confirm the Cover letter requirement)"
	case d.letter() && a.ResumeOnly && strip(d.text) != "":
		return "  skip  cover-letter.md (Resume only)"
	case strip(d.text) != "":
		return ""
	case d.letter() && a.CoverLetterPDFReady():
		return "  skip  cover-letter.md (current PDF available)"
	default:
		return "  skip  " + d.name + " is empty -- ask the agent to write it first"
	}
}

// gateDocuments runs every gate on every Document, then checks their links, before any is
// compiled: a later gate failure must leave no PDF of an earlier one behind.
func (r *run) gateDocuments(ctx context.Context, documents []document, company, headline, jd string, opts Options) error {
	for _, d := range documents {
		var notes []string
		var err error
		if d.letter() {
			notes, err = r.gates.CheckLetter(d.text, company)
		} else {
			notes, err = r.gates.CheckResume(d.text, headline, jd)
		}
		r.note(notes...)
		if err != nil {
			return gateFailed(err)
		}
	}
	if !opts.SkipURLCheck {
		notes, err := checkLinks(ctx, r.Transport, documents, r.gates.Profile.links())
		r.note(notes...)
		if err != nil {
			return err
		}
	}
	overrides, err := r.overrides()
	if err != nil {
		return err
	}
	if len(overrides) > 0 {
		r.note("  templates: Workspace " + strings.Join(overrides, ", "))
	}
	return nil
}

// publishApplication publishes pdfs, unless the Cover letter requirement or files changed
// while they were made, and moves a Lead to Draft.
func (r *run) publishApplication(ctx context.Context, in applicationInputs, documents []document, pdfs [][]byte) error {
	a, folder := in.app, in.folder
	unclear := a.CoverLetterRequirement == store.LetterUnclear
	return r.publish(ctx, func(s *store.Store) (err error) {
		now, err := s.Rescan(folder)
		if err != nil {
			return err
		}
		if now == nil || now.Malformed != nil || now.CoverLetterRequirement != a.CoverLetterRequirement || now.ResumeOnly != a.ResumeOnly ||
			(!unclear && !now.ResumeOnly && strip(in.letter) == "" && !now.CoverLetterPDFReady()) {
			return &Failure{Kind: Changed, Message: "Cover letter requirements or files changed during the build. Check the Application and build again."}
		}
		for i, d := range documents {
			path, err := s.PublishPDF(folder, d.pdfName, pdfs[i])
			if store.Made(err) {
				r.note("  warning  " + err.Error())
			} else if err != nil {
				return pdfPublishError(err, d.letter() && len(r.result.PDFs) > 0)
			}
			r.result.PDFs = append(r.result.PDFs, path)
		}
		if r.result.MovedToDraft, err = s.AppendDraft(folder, time.Now()); err != nil {
			return unusable(err)
		}
		return nil
	})
}

// CV builds cv/<name>.md into cv/out/<name>/, replacing what that folder held. It runs
// every gate that needs no JD, and writes no meta.yml. headline overrides the Profile's
// General one when not nil.
func (b Builder) CV(ctx context.Context, name string, headline *string, opts Options) (Result, error) {
	return b.build(ctx, opts, func(r *run) error { return r.cv(ctx, name, headline) })
}

func (r *run) cv(ctx context.Context, name string, override *string) error {
	stem, ok := store.CVName(strip(name))
	if !ok {
		return &Failure{Kind: Invalid, Message: "rolecall: --cv " + repr(name) + " -- name a CV in cv/, such as --cv general"}
	}
	path := filepath.Join(r.root, "cv", stem+".md")
	var spelling *store.CVSpellingError
	if err := r.Store.CheckCVSpelling(stem); errors.As(err, &spelling) {
		return &Failure{Kind: NotFound, Message: "rolecall: no CV at " + path + ". cv/" + spelling.Name + ".md is there in other capitals: use the name " + spelling.Name + "."}
	} else if err != nil {
		return err
	}
	text, ok, err := r.lookup(path)
	if err != nil {
		return err
	}
	if !ok {
		return &Failure{Kind: NotFound, Message: "rolecall: no CV at " + path + ". Write cv/" + stem + ".md first."}
	}
	r.turn.yield() // all is read
	mdName := "cv/" + stem + ".md"
	if strip(text) == "" {
		return &Failure{Kind: GateFailed, Message: "\nNothing built. " + mdName + " is empty."}
	}
	headline, err := r.gates.Profile.CVHeadline(override)
	if err != nil {
		if override != nil {
			return &Failure{Kind: Invalid, Message: err.Error()}
		}
		return gateFailed(err)
	}
	values := r.substitutions(headline)
	r.note("  " + mdName)
	notes, err := r.gates.CheckCV(mdName, text)
	r.note(notes...)
	if err != nil {
		return gateFailed(err)
	}
	d := document{mdName, resumeTemplate, cvPDF(r.contact.Name(), stem), text}
	if isWindows {
		d.pdfName = store.WindowsPDFName(d.pdfName)
	}
	pdf, err := r.compile(ctx, d, values)
	if err != nil {
		return err
	}
	var published string
	err = r.publish(ctx, func(s *store.Store) (err error) {
		published, err = s.PublishCVPDF(stem, d.pdfName, pdf)
		if err != nil {
			warning := pdfCleanupWarning(err)
			if store.Made(err) {
				warning = "  warning  " + err.Error()
			}
			if published == "" || warning == "" {
				return pdfPublishError(err, false)
			}
			r.note(warning)
		}
		published, err = store.Absolute(published)
		return err
	})
	if err != nil {
		return err
	}
	r.result.PDFs = append(r.result.PDFs, published)
	r.note("\nDone. " + published)
	return nil
}

// substitution is a Template marker and the text that replaces it.
type substitution struct{ marker, value string }

// The markers every document Template must hold.
const (
	markerBody    = "BODY"
	markerContact = "CONTACT"
	markerName    = "NAME"
)

// substitutions are the markers filled from the Profile. The Templates put them in
// string literals, so a quote or backslash is escaped to stay text.
func (r *run) substitutions(headline string, omit ...string) []substitution {
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	return []substitution{
		{markerName, escape(r.contact.Name())},
		{markerContact, escape(r.contact.Line(omit...))},
		{"CONTACT2", escape(r.contact.WorkRights())},
		{"DATELINE", time.Now().Format("02 January 2006")},
		{"HEADLINE", escape(headline)},
	}
}

// template is the Template file the Build uses for name: the Workspace's own copy when
// it has one, else the Plugin's. brand.typ at the Workspace root is the older override
// spot, and still counts when templates/brand.typ is absent.
func (r *run) template(name string) (TemplateFile, error) {
	shipped := filepath.Join(r.plugin, templatesDir, name)
	file := TemplateFile{Name: name, Path: shipped, ShippedPath: shipped}
	data, err := os.ReadFile(shipped)
	if err != nil {
		return file, unusable(err)
	}
	file.Data, file.ShippedData = data, data
	if r.templatePreset != "" {
		if r.templatePreset == store.TemplateLargeText && name != brandTemplate {
			file.Data, err = largeTextTemplate(name, data)
		}
		return file, err
	}
	candidates := []string{filepath.Join(r.root, templatesDir, name)}
	if name == brandTemplate {
		candidates = append(candidates, filepath.Join(r.root, name))
	}
	for _, candidate := range candidates {
		own, err := r.file(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return file, unusable(err)
		}
		file.Path, file.Data = candidate, own
		break
	}
	return file, nil
}

// overrides are the Workspace's Template copies in use, as Workspace-relative paths.
func (r *run) overrides() ([]string, error) {
	var found []string
	for _, name := range templateNames {
		file, err := r.template(name)
		if err != nil {
			return nil, err
		}
		if file.Path == file.ShippedPath {
			continue
		}
		rel, err := filepath.Rel(r.root, file.Path)
		if err != nil {
			return nil, unusable(err)
		}
		found = append(found, filepath.ToSlash(rel))
	}
	return found, nil
}

// compile makes one Document's PDF in a scratch folder outside the Workspace, checks its
// text and returns it.
func (r *run) compile(ctx context.Context, d document, values []substitution) ([]byte, error) {
	// A title or company from an ad must not steer where the PDF is written.
	if d.pdfName != filepath.Base(d.pdfName) || strings.ContainsAny(d.pdfName, "/\\\x00") ||
		(isWindows && !filepath.IsLocal(d.pdfName)) {
		return nil, &Failure{Kind: GateFailed, Message: "\n  " + d.name + " cannot be built: the PDF name " + repr(d.pdfName) +
			" is not a file name. Remove path separators or NUL from the title or company in meta.yml, or the Profile name."}
	}
	scratch, exposed, err := private.MkdirTemp("", "rolecall-build-*")
	if err != nil {
		return nil, unusable(err)
	}
	if exposed != nil {
		r.note(private.Note("The temporary folder this Build used", exposed))
	}
	defer func() { _ = os.RemoveAll(scratch) }()

	brand, err := r.template(brandTemplate)
	if err != nil {
		return nil, err
	}
	layout, err := r.template(d.template)
	if err != nil {
		return nil, err
	}
	source, err := r.source(ctx, scratch, d, universalNewlines(string(layout.Data)), values)
	if err != nil {
		return nil, err
	}
	pdf, err := r.typeset(ctx, scratch, d, source, brand.Data)
	if err != nil {
		return nil, err
	}
	r.note("  built " + d.pdfName)
	if err := r.checkText(ctx, pdf, d, []TemplateFile{brand, layout}); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(pdf)
	if err != nil {
		return nil, unusable(err)
	}
	return data, nil
}

// source is the Document's Typst source: pandoc's markup inside the Template.
func (r *run) source(ctx context.Context, scratch string, d document, template string, values []substitution) (string, error) {
	// --sandbox keeps pandoc from reading any file or address the Markdown names.
	out := process.Capture(ctx, toolTimeout, process.Job{
		Name:  pandoc,
		Args:  []string{"--sandbox", "--from", "markdown+smart", "--to", "typst", "--wrap", "none", "-"},
		Dir:   scratch,
		Stdin: keepLineBreaks(d.text),
	})
	if out.Err != nil {
		return "", toolFailed(pandoc, d.name, out.Err, out.Stderr)
	}
	body := stripFirstHeading(universalNewlines(out.Stdout))
	if d.template == resumeTemplate {
		body = skillsAsChips(body, d.text)
	} else {
		var subject string
		subject, body = liftSubject(body)
		values = append(values[:len(values):len(values)], substitution{"SUBJECT", subject})
	}
	values = append(values[:len(values):len(values)], substitution{markerBody, body})
	for _, v := range values {
		token := "{{" + v.marker + "}}"
		if strings.Contains(template, token) {
			template = strings.ReplaceAll(template, token, v.value)
			continue
		}
		switch v.marker {
		case markerBody, markerContact, markerName:
			return "", &Failure{Kind: GateFailed, Message: d.template + " is missing the " + token + " marker."}
		}
	}
	return template, nil
}

func toolFailed(tool, name string, err error, detail string) error {
	if strings.TrimSpace(detail) == "" {
		detail = ""
	}
	message := tool + " failed on " + name + ":"
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		message = err.Error() + " on " + name
	}
	return &Failure{Kind: ExternalFailed, Message: message, Detail: detail, Err: err}
}

// typeset compiles source to a PDF in scratch and returns its path. typst sees only a
// scratch root holding the Plugin's Templates and the brand in use: it can read no other
// file, finds no installed package and can fetch none. Nothing is written into the
// Plugin. The Build uses the Plugin's bundled fonts.
func (r *run) typeset(ctx context.Context, scratch string, d document, source string, brand []byte) (string, error) {
	root := filepath.Join(scratch, "root")
	packages := filepath.Join(scratch, "packages")
	pdf := filepath.Join(scratch, "pdf", d.pdfName)
	shipped := filepath.Join(r.plugin, templatesDir)
	for _, dir := range []string{root, packages, filepath.Dir(pdf)} {
		if err := os.MkdirAll(dir, scratchDirMode); err != nil {
			return "", unusable(err)
		}
	}
	if err := copyTemplates(shipped, filepath.Join(root, templatesDir)); err != nil {
		return "", unusable(err)
	}
	src := filepath.Join(root, "."+strings.TrimSuffix(d.pdfName, ".pdf")+".typ")
	for path, data := range map[string][]byte{filepath.Join(root, templatesDir, brandTemplate): brand, src: []byte(source)} {
		if err := os.WriteFile(path, data, scratchFileMode); err != nil {
			return "", unusable(err)
		}
	}
	rootArg, packagesArg, srcArg, pdfArg := root, packages, src, pdf
	fontPath := filepath.Join(shipped, fontsDir)
	if isWindows {
		// The scratch paths are inside Dir. Keep the arguments short and avoid putting
		// the drive or any Windows verbatim path prefix in Typst's project root.
		rootArg, packagesArg = "root", "packages"
		srcArg = filepath.Join(rootArg, filepath.Base(src))
		pdfArg = filepath.Join("pdf", filepath.Base(pdf))
		// Typst's font discovery also needs to work when the Plugin is installed
		// under a long Windows path. Keep the fonts outside the Template root.
		if err := os.CopyFS(filepath.Join(scratch, fontsDir), os.DirFS(fontPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", unusable(err)
		}
		fontPath = fontsDir
	}
	out := process.Capture(ctx, toolTimeout, process.Job{
		Name: typst,
		Args: []string{"compile", "--root", rootArg, "--font-path", fontPath,
			"--package-path", packagesArg, "--package-cache-path", packagesArg, srcArg, pdfArg},
		Dir: scratch,
		Env: noNetwork,
	})
	if out.Err != nil {
		return "", typstFailed(d.name, out)
	}
	return pdf, nil
}

// typstFailed adds why a package import cannot work to typst's own words for it.
func typstFailed(name string, out process.CapturedResult) error {
	detail := out.Stdout + "\n" + out.Stderr
	if strings.Contains(detail, "failed to download package") || strings.Contains(detail, "package not found") {
		detail += "\n  A build loads no Typst packages. Copy the code the Template needs into it."
	}
	return toolFailed(typst, name, out.Err, detail)
}

// copyTemplates copies the Plugin's Templates, less the fonts.
func copyTemplates(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if entry.Name() == fontsDir && rel != "." {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), scratchDirMode)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), data, scratchFileMode)
	})
}

// checkText reads the PDF back as an applicant tracking system would, and holds it to
// CheckPDF. Without pdftotext there is nothing to read it with.
func (r *run) checkText(ctx context.Context, pdf string, d document, templates []TemplateFile) error {
	reader, err := process.LookPath(pdftotext)
	if err != nil {
		return nil
	}
	// A reader that fails prints nothing, which the contact gate then reports.
	read := func(tool, path string, args ...string) (string, error) {
		if isWindows && tool == pdftotext {
			args = append([]string{"-enc", "UTF-8"}, args...)
		}
		out := process.Capture(ctx, toolTimeout, process.Job{Name: path, Args: args})
		if errors.Is(out.Err, context.DeadlineExceeded) || errors.Is(out.Err, context.Canceled) {
			return "", toolFailed(tool, d.name, out.Err, "")
		}
		return out.Stdout, nil
	}
	var text PDF
	if text.Layout, err = read(pdftotext, reader, "-layout", pdf, "-"); err != nil {
		return err
	}
	if fonts, lookupErr := process.LookPath(pdffonts); lookupErr == nil {
		if text.Fonts, err = read(pdffonts, fonts, pdf); err != nil {
			return err
		}
	}
	if text.Raw, err = read(pdftotext, reader, pdf, "-"); err != nil {
		return err
	}
	source := Source{Name: d.name, Markdown: d.text, Letter: d.letter(), ResumePageTarget: r.resumePageTarget}
	notes, err := CheckPDF(source, text, r.contact, TemplateHint(d.letter(), templates))
	r.note(notes...)
	if err != nil {
		return gateFailed(err)
	}
	return nil
}
