package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Ask each time (ADR-0024, docs/reference/mcp.md → Guardrails): the client puts one change to
// the Owner, and only an accept lets it go ahead. Nothing is held while the Owner decides, so
// the change is looked at again, under the Workspace lock, before it is made.
//
// How the answer comes back depends on the protocol the client speaks. From 2026-07-28 the
// call ends with the question, and the client calls again with the answer and the token that
// came with it. Before that, the server asks the client while the call waits.

// askWait is how long the Owner has to answer. The protocol sets no limit. It is long enough
// to look at the item in Rolecall first.
const askWait = 5 * time.Minute

// approvalID names the one question a call asks.
const approvalID = "approval"

// embeddedQuestions is the first protocol version that takes the question as a result, and
// refuses a request from the server while a call runs.
const embeddedQuestions = "2026-07-28"

// proposal is one change as the Owner is asked about it.
type proposal struct {
	guardrail Guardrail
	message   string
	// shown is a digest of the item as it is, and of all the Owner is told of the change. An
	// approval is of that, and of nothing it has become since.
	shown [sha256.Size]byte
}

// asked is a proposal a client was given to put to the Owner, in answer to one call.
type asked struct {
	proposal
	session *sdk.ServerSession
	call    [sha256.Size]byte
	expires time.Time
}

// asks holds what this process has asked and has no answer to yet, by the token the client
// must send back. The client is not trusted to say what was asked: it holds only the token,
// which is random and good for one answer.
type asks struct {
	wait    time.Duration
	mu      sync.Mutex
	pending map[string]asked
	// interviewer is the session that began the first setup of a Profile, or nil
	// (writer.interviewing).
	interviewer *sdk.ServerSession
}

func newAsks() *asks { return &asks{wait: askWait, pending: map[string]asked{}} }

// questionResult is a call that ended with a question for the client to put to the Owner in
// place of a result, and the Guardrail that asks it.
type questionResult struct {
	*sdk.CallToolResult
	guardrail Guardrail
}

// put remembers p as asked in answer to req and returns the question for the client.
func (a *asks) put(req *sdk.CallToolRequest, in any, p proposal) (*questionResult, error) {
	call, err := callDigest(req.Params.Name, in)
	if err != nil {
		return nil, err
	}
	token, now := rand.Text(), time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for old, q := range a.pending {
		if now.After(q.expires) {
			delete(a.pending, old)
		}
	}
	a.pending[token] = asked{proposal: p, session: req.Session, call: call, expires: now.Add(a.wait)}
	result := &sdk.CallToolResult{InputRequests: sdk.InputRequestMap{approvalID: question(p)}, RequestState: token}
	return &questionResult{result, p.guardrail}, nil
}

// take is the proposal whose answer req carries, once: the token is spent whatever the
// answer is. It is an error when nothing waits under the token, or what waits was asked of
// another session, tool or arguments, or too long ago. Only the last names the Guardrail.
func (a *asks) take(req *sdk.CallToolRequest, in any) (proposal, error) {
	call, err := callDigest(req.Params.Name, in)
	a.mu.Lock()
	defer a.mu.Unlock()
	q, found := a.pending[req.Params.RequestState]
	delete(a.pending, req.Params.RequestState)
	if err != nil || !found || q.session != req.Session || q.call != call {
		return proposal{}, errUnapproved
	}
	if time.Now().After(q.expires) {
		return proposal{}, refusedBy(q.guardrail, "unapproved", "asked them, and the answer came too late", askInstead)
	}
	return q.proposal, nil
}

// callDigest is a digest of a call: its tool and its input as run is given it, so however a
// client spaces or orders the arguments.
func callDigest(name string, in any) ([sha256.Size]byte, error) {
	raw, err := json.Marshal([]any{name, in})
	return sha256.Sum256(raw), err
}

// question is p as a form with nothing to fill in: accepting it is the approval.
func question(p proposal) *sdk.ElicitParams {
	return &sdk.ElicitParams{Mode: "form", Message: p.message,
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}}}
}

// canAsk reports that the client can show the Owner a question. A client that says only that
// it has elicitation means forms.
func canAsk(req *sdk.CallToolRequest) bool {
	c := req.ClientCapabilities()
	return c != nil && c.Elicitation != nil && (c.Elicitation.Form != nil || c.Elicitation.URL == nil)
}

// asksWithinCall reports that req's client is asked while the call waits.
func asksWithinCall(req *sdk.CallToolRequest) bool {
	p := req.Session.InitializeParams()
	return p != nil && p.ProtocolVersion < embeddedQuestions
}

// answered reports that req brings an answer to a question.
func answered(req *sdk.CallToolRequest) bool {
	return req.Params.RequestState != "" || len(req.Params.InputResponses) > 0
}

// errUnapproved refuses an answer to nothing that was asked.
var errUnapproved = &Error{Code: Refused, Reason: "unapproved: no question put to the Owner is waiting for this answer. It was answered already, waited too long, " +
	"or was about another change, so nothing was changed. " + askInstead}

// guarded runs a call of the tool called name, as far as the Owner's Guardrails let it. The
// result it gives, if any, is the question the client must put to the Owner before it calls
// again.
func (w *writer) guarded(ctx context.Context, req *sdk.CallToolRequest, name string, in any, run func(*writer) error) (*questionResult, error) {
	// An answer is only ever to a question of this process's, whatever the modes are now.
	if answered(req) && !unguarded(name) {
		p, err := w.asks.take(req, in)
		if err != nil {
			return nil, err
		}
		given, _ := req.Params.InputResponses[approvalID].(*sdk.ElicitResult)
		if err := notApproved(p.guardrail, given); err != nil {
			return nil, err
		}
		_, err = w.attempt(ctx, req, name, in, run, &p)
		return nil, err
	}
	p, err := w.attempt(ctx, req, name, in, run, nil)
	if err != nil || p == nil {
		return nil, err
	}
	if !asksWithinCall(req) {
		return w.asks.put(req, in, *p)
	}
	if err := w.elicit(ctx, req, *p); err != nil {
		return nil, err
	}
	_, err = w.attempt(ctx, req, name, in, run, p)
	return nil, err
}

// attempt runs the call when the modes allow it, or when approved is what the Owner said yes
// to and nothing about it has changed. Otherwise it returns what to ask the Owner, once the
// call has passed every check it makes before its first write.
func (w *writer) attempt(ctx context.Context, req *sdk.CallToolRequest, name string, in any, run func(*writer) error, approved *proposal) (ask *proposal, err error) {
	err = w.exclusively(ctx, func(w *writer) error {
		guardrail, err := checkGuardrails(w.store, name, in)
		if err != nil {
			return err
		}
		if approved != nil {
			now, err := w.propose(ctx, name, in, approved.guardrail)
			if err != nil {
				return err
			}
			if now.shown != approved.shown {
				return refusedBy(approved.guardrail, "changed", "asked them about something that changed before they answered", readAgain)
			}
			return run(w)
		}
		if guardrail == "" {
			return w.beginsInterview(req, name, in, run)
		}
		if w.interviewing(req, name, in) {
			return run(w)
		}
		if !canAsk(req) {
			return refusedBy(guardrail, "cannot_ask", "is set to Ask each time, and this client can't show the prompt", neverRetry)
		}
		writes, err := w.rehearse(ctx, run)
		if err != nil || !writes {
			return err
		}
		p, err := w.propose(ctx, name, in, guardrail)
		ask = &p
		return err
	})
	if err != nil {
		return nil, err
	}
	return ask, nil
}

// rehearse runs a call up to its first write. It reports whether there is one; without one
// the call is done, with run's result, as it changes nothing.
func (w *writer) rehearse(ctx context.Context, run func(*writer) error) (writes bool, err error) {
	wrote, err := w.store.Rehearse(ctx, func(s *store.Store) error {
		return run(&writer{store: s, turn: w.turn, asks: w.asks})
	})
	var coded *Error
	if wrote || store.WouldWrite(err) || errors.As(err, &coded) && coded.rehearsed {
		return true, nil
	}
	return false, err
}

// elicit asks the client to put p to the Owner while the call waits. Only an approval is no
// error.
func (w *writer) elicit(ctx context.Context, req *sdk.CallToolRequest, p proposal) error {
	waiting, cancel := context.WithTimeout(ctx, w.asks.wait)
	defer cancel()
	given, err := req.Session.Elicit(waiting, question(p))
	switch {
	case ctx.Err() != nil:
		return &Error{Code: errWriteCancelled.Code, Reason: errWriteCancelled.Reason, guardrail: p.guardrail}
	case waiting.Err() != nil:
		return refusedBy(p.guardrail, "declined", "asked them, and they did not answer within "+
			strconv.Itoa(int(w.asks.wait.Minutes()))+" minutes", askInstead)
	case err != nil:
		return refusedBy(p.guardrail, "cannot_ask", "is set to Ask each time, and this client failed to show the prompt", neverRetry)
	}
	return notApproved(p.guardrail, given)
}

// notApproved is the refusal of any answer but an explicit approval, and nil for that.
func notApproved(g Guardrail, given *sdk.ElicitResult) error {
	switch {
	case given != nil && given.Action == "accept":
		return nil
	case given != nil && given.Action == "decline":
		return refusedBy(g, "declined", "asked them, and they declined this change", askInstead)
	}
	return refusedBy(g, "declined", "asked them, and they dismissed the prompt without approving", askInstead)
}
