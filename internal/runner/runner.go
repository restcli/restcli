package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/restcli/restcli/v3/internal/env"
	"github.com/restcli/restcli/v3/internal/httpexec"
	"github.com/restcli/restcli/v3/internal/parser"
	"github.com/restcli/restcli/v3/internal/script"
)

// EndRequestName is the setNextRequest target that stops the current file
// (restcli extension, same as the Kotlin implementation).
const EndRequestName = "_END_"

// DefaultMaxSteps bounds the requests executed per file, so a setNextRequest
// cycle cannot run forever.
const DefaultMaxSteps = 10000

// EventKind identifies a runner event.
type EventKind int

const (
	// FileStart: File is set (Path, Start; File/ParseErr are filled in).
	FileStart EventKind = iota + 1
	// RequestStart: File and Request are set; only Index/Name/Method/URL
	// (raw)/Line/Source/Start are filled in.
	RequestStart
	// RequestDone: Request is complete.
	RequestDone
	// FileDone: File is complete.
	FileDone
	// Warning: Message is set (e.g. setNextRequest to an unknown name).
	Warning
)

// Event is emitted while running so output can stream.
type Event struct {
	Kind    EventKind
	File    *FileResult
	Request *RequestResult
	Message string
}

// Options configure a Runner. Zero values get sensible defaults.
type Options struct {
	// Env is the loaded environment (nil: none).
	Env *env.Env
	// HTTP configures the executor when Executor is nil.
	HTTP httpexec.Options
	// Executor sends requests; nil creates one from HTTP (shared cookie jar for
	// the whole run).
	Executor *httpexec.Executor
	// Engine runs scripts; nil = script.New().
	Engine *script.Engine
	// Globals is client.global, shared by every file of the run; nil = new store.
	Globals *script.Store
	// Dynamic provides {{$...}} variables; nil = env.NewDynamic().
	Dynamic *env.Dynamic
	// ReadFile reads body files; nil = os.ReadFile.
	ReadFile env.ReadFileFunc
	// OnEvent, if set, receives events synchronously.
	OnEvent func(Event)
	// MaxSteps per file; 0 = DefaultMaxSteps.
	MaxSteps int
}

// Runner executes .http files.
type Runner struct {
	opts         Options
	ownsExecutor bool
}

// New returns a Runner, filling defaults.
func New(opts Options) *Runner {
	owns := opts.Executor == nil
	if owns {
		opts.Executor = httpexec.New(opts.HTTP)
	}
	if opts.Engine == nil {
		opts.Engine = script.New()
	}
	if opts.Globals == nil {
		opts.Globals = script.NewStore()
	}
	if opts.Dynamic == nil {
		opts.Dynamic = env.NewDynamic()
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = DefaultMaxSteps
	}
	return &Runner{opts: opts, ownsExecutor: owns}
}

// Close releases the executor if the Runner created it.
func (r *Runner) Close() {
	if r.ownsExecutor {
		r.opts.Executor.Close()
	}
}

// Globals returns the run's client.global store.
func (r *Runner) Globals() *script.Store { return r.opts.Globals }

// Run parses and executes the files in order. Requests run sequentially;
// client.global and the cookie jar are shared across files. Errors never stop
// the run (only ctx cancellation does); they are recorded in the model.
func (r *Runner) Run(ctx context.Context, paths []string) *Run {
	run := &Run{Start: time.Now()}
	for _, p := range paths {
		if ctx.Err() != nil {
			break
		}
		run.Files = append(run.Files, r.RunFile(ctx, p))
	}
	run.Globals = r.opts.Globals.Snapshot()
	run.Duration = time.Since(run.Start)
	return run
}

// RunFile parses and executes one file.
func (r *Runner) RunFile(ctx context.Context, path string) *FileResult {
	fr := &FileResult{Path: path, Start: time.Now()}
	fr.File, fr.ParseErr = parser.ParseFile(path)
	r.emit(Event{Kind: FileStart, File: fr})
	if fr.ParseErr == nil {
		r.execFile(ctx, fr)
	}
	fr.Duration = time.Since(fr.Start)
	r.emit(Event{Kind: FileDone, File: fr})
	return fr
}

func (r *Runner) execFile(ctx context.Context, fr *FileResult) {
	reqs := fr.File.Requests
	fileVars := env.EvalFileVars(fr.File.Variables,
		env.Layers{Globals: r.opts.Globals, Env: r.opts.Env}, r.opts.Dynamic)

	// setNextRequest semantics follow the Kotlin HttpRequestFilesExecutor:
	// after a request, jump to the first request with that name in the current
	// file; `_END_` stops the file; an unknown name is a warning and execution
	// continues in order.
	idx := 0
	for steps := 0; idx < len(reqs); steps++ {
		if err := ctx.Err(); err != nil {
			fr.Err = err
			return
		}
		if steps >= r.opts.MaxSteps {
			fr.Err = fmt.Errorf("stopped after %d requests (setNextRequest loop?)", steps)
			return
		}
		res := r.execRequest(ctx, fr, idx, reqs[idx], fileVars)
		fr.Requests = append(fr.Requests, res)

		next := idx + 1
		if res.HasNextRequest {
			name := res.NextRequest
			if name == EndRequestName {
				return
			}
			if j := indexOfName(reqs, name); j >= 0 {
				next = j
			} else {
				r.warn(fr, fmt.Sprintf("setNextRequest: request %q is not defined in %s; continuing in order", name, fr.Path))
			}
		}
		idx = next
	}
}

func indexOfName(reqs []*parser.Request, name string) int {
	for i, q := range reqs {
		if q.Name == name {
			return i
		}
	}
	return -1
}

func (r *Runner) warn(fr *FileResult, msg string) {
	fr.Warnings = append(fr.Warnings, msg)
	r.emit(Event{Kind: Warning, File: fr, Message: msg})
}

func (r *Runner) execRequest(ctx context.Context, fr *FileResult, idx int, pr *parser.Request, fileVars env.Map) *RequestResult {
	res := &RequestResult{
		Index:  idx,
		Name:   pr.Name,
		Method: pr.Method,
		URL:    pr.URL,
		Line:   pr.Line,
		Source: pr,
		Start:  time.Now(),
	}
	r.emit(Event{Kind: RequestStart, File: fr, Request: res})
	defer func() {
		res.Duration = time.Since(res.Start)
		r.emit(Event{Kind: RequestDone, File: fr, Request: res})
	}()

	// 1. Pre-request scripts (shared request.variables store).
	vars := script.NewStore()
	for _, s := range pr.PreScripts {
		sr := r.runScript(s, fr.File.Path, func(src script.Source) *script.Result {
			return r.opts.Engine.RunPreRequest(src, vars, r.opts.Env, r.opts.Globals)
		})
		res.PreScripts = append(res.PreScripts, sr)
		if sr.Failed(false) {
			// ijhttp crashes the whole run here; restcli marks the request
			// failed, does not send it and continues.
			res.RequestVars = vars.Snapshot()
			return res
		}
	}
	res.RequestVars = vars.Snapshot()

	// 2. Resolve variables.
	resolver := &env.Resolver{
		Vars: env.Layers{
			RequestVars: vars,
			FileVars:    fileVars,
			Globals:     r.opts.Globals,
			Env:         r.opts.Env,
		},
		Dynamic: r.opts.Dynamic,
	}
	req, err := resolver.ResolveRequest(pr, r.opts.ReadFile)
	if err != nil {
		res.ResolveErr = err
		return res
	}
	res.Request = req
	res.Method, res.URL = req.Method, req.URL

	// 3. HTTP.
	resp, err := r.opts.Executor.Do(ctx, req)
	if err != nil {
		res.TransportErr = err
		return res
	}
	res.Response = resp

	// 4. Response handlers.
	for _, s := range pr.ResponseScripts {
		sr := r.runScript(s, fr.File.Path, func(src script.Source) *script.Result {
			return r.opts.Engine.RunResponseHandler(src, resp, r.opts.Globals)
		})
		res.ResponseScripts = append(res.ResponseScripts, sr)
		if sr.Result != nil && sr.Result.HasNextRequest {
			res.NextRequest, res.HasNextRequest = sr.Result.NextRequest, true
		}
	}
	return res
}

func (r *Runner) runScript(s parser.Script, httpFile string, exec func(script.Source) *script.Result) *ScriptRun {
	sr := &ScriptRun{Script: s}
	src, err := script.FromScript(s, httpFile)
	if err != nil {
		sr.LoadErr = err
		return sr
	}
	sr.Source = src
	sr.Result = exec(src)
	return sr
}

func (r *Runner) emit(ev Event) {
	if r.opts.OnEvent != nil {
		r.opts.OnEvent(ev)
	}
}
