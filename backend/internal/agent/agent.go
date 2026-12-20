package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/usage"
)

const MaxCallsPerTurn = 10

// turnTimeout bounds a whole turn. The turn runs detached from the HTTP request so a
// closed tab doesn't leave the conversation half-written.
const turnTimeout = 3 * time.Minute

var ErrLLM = errors.New("llm call failed")

const (
	noticeRefusal   = "這個請求被拒絕了，換個說法試試"
	noticeTurnLimit = "這個回合太長了，先停在這裡"
	noticeTruncated = "回覆太長被截斷了，請要求短一點的內容"
	noticeQuota     = "你的決定已經生效，但今天的試用次數用完了，AI 明天才能繼續回覆"
)

type Agent struct {
	llm   LLM
	convs *Conversations
	exec  *ToolExecutor
	posts *post.Repo
	use   *usage.Usage
	clk   clock.Clock
}

func New(llm LLM, convs *Conversations, exec *ToolExecutor, posts *post.Repo, use *usage.Usage, clk clock.Clock) *Agent {
	return &Agent{llm: llm, convs: convs, exec: exec, posts: posts, use: use, clk: clk}
}

// pendingResult is a tool result held back while some tool calls of the same assistant
// message wait for approval. Pending marks the placeholders.
type pendingResult struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error"`
	Pending   bool   `json:"pending"`
}

func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), turnTimeout)
}

func (a *Agent) Send(ctx context.Context, s auth.Session, convID, text string) (View, error) {
	if _, err := a.convs.Get(ctx, s.Principal, convID); err != nil {
		return View{}, err
	}
	if err := a.use.Consume(ctx, s); err != nil {
		return View{}, err
	}
	ctx, cancel := detach(ctx)
	defer cancel()
	c, err := a.convs.Begin(ctx, s.Principal, convID, StatusIdle)
	if err != nil {
		return View{}, err
	}
	start := len(c.Messages)
	c.Messages = append(c.Messages, a.llm.UserMessage(text))
	return a.run(ctx, s, c, start)
}

func (a *Agent) Decide(ctx context.Context, s auth.Session, actionID string, approve bool, reason string) (View, error) {
	act, err := a.convs.GetAction(ctx, s.Principal, actionID)
	if err != nil {
		return View{}, err
	}
	if err := a.convs.DecideAction(ctx, act.ID, approve, reason); err != nil {
		return View{}, err
	}
	// Count what is still pending only after recording this decision, so of two
	// concurrent last decisions at least one sees zero. Begin lets only one resume.
	remaining, err := a.pendingInTurn(ctx, s, act.ConversationID)
	if err != nil {
		return View{}, err
	}
	if remaining > 0 {
		return a.View(ctx, s, act.ConversationID)
	}

	ctx, cancel := detach(ctx)
	defer cancel()
	c, err := a.convs.Begin(ctx, s.Principal, act.ConversationID, StatusAwaitingApproval)
	if errors.Is(err, ErrBusy) {
		// Another request recorded the other last decision and is resuming the turn.
		return a.View(ctx, s, act.ConversationID)
	}
	if err != nil {
		return View{}, err
	}
	acts, err := a.convs.ActionsFor(ctx, c.ID)
	if err != nil {
		a.abort(ctx, c.ID, StatusAwaitingApproval)
		return View{}, err
	}
	byToolUse := map[string]Action{}
	for _, o := range acts {
		byToolUse[o.ToolUseID] = o
	}

	results := make([]ToolResult, 0, len(c.PendingResults))
	for _, raw := range c.PendingResults {
		var pr pendingResult
		if err := json.Unmarshal(raw, &pr); err != nil {
			a.abort(ctx, c.ID, StatusAwaitingApproval)
			return View{}, err
		}
		if pr.Pending {
			o := byToolUse[pr.ToolUseID]
			if o.Status == ActionApproved {
				pr.Content, pr.IsError = a.exec.Execute(ctx, s.Principal, o.ToolName, o.Input)
			} else {
				why := o.RejectReason
				if why == "" {
					why = "未提供"
				}
				pr.Content, pr.IsError = "使用者拒絕了這個動作。理由："+why, true
			}
		}
		results = append(results, ToolResult{ToolUseID: pr.ToolUseID, Content: pr.Content, IsError: pr.IsError})
	}
	c.Messages = append(c.Messages, a.llm.ToolResults(results)...)
	c.PendingResults = nil
	// Resuming calls the model again, so it costs a turn like sending does; otherwise
	// rejecting over and over would be free. The decision itself has already applied.
	if err := a.use.Consume(ctx, s); errors.Is(err, usage.ErrSessionLimit) || errors.Is(err, usage.ErrGlobalLimit) {
		return a.finish(ctx, s, c, StatusIdle, noticeQuota)
	} else if err != nil {
		a.finish(ctx, s, c, StatusIdle, "")
		return View{}, err
	}
	// Approved tools already ran; if the model call fails, keep their results so the
	// model sees them next turn.
	return a.run(ctx, s, c, len(c.Messages))
}

// pendingInTurn counts undecided actions that belong to the turn waiting for approval.
// Pending actions left by an earlier failed turn don't count.
func (a *Agent) pendingInTurn(ctx context.Context, s auth.Session, convID string) (int, error) {
	c, err := a.convs.Get(ctx, s.Principal, convID)
	if err != nil {
		return 0, err
	}
	waiting := map[string]bool{}
	for _, raw := range c.PendingResults {
		var pr pendingResult
		if json.Unmarshal(raw, &pr) == nil && pr.Pending {
			waiting[pr.ToolUseID] = true
		}
	}
	acts, err := a.convs.ActionsFor(ctx, convID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range acts {
		if o.Status == ActionPending && waiting[o.ToolUseID] {
			n++
		}
	}
	return n, nil
}

func (a *Agent) abort(ctx context.Context, convID, status string) {
	a.convs.Abort(context.WithoutCancel(ctx), convID, status)
}

func (a *Agent) finish(ctx context.Context, s auth.Session, c Conversation, status, notice string) (View, error) {
	ctx = context.WithoutCancel(ctx)
	c.Status = status
	if err := a.convs.Save(ctx, c); err != nil {
		a.abort(ctx, c.ID, StatusIdle)
		return View{}, err
	}
	v, err := a.View(ctx, s, c.ID)
	v.Notice = notice
	return v, err
}

// run calls the model until it ends the turn, asks for approval, or hits the call limit.
// On a model error, messages after rollbackTo are dropped.
func (a *Agent) run(ctx context.Context, s auth.Session, c Conversation, rollbackTo int) (View, error) {
	for calls := 0; calls < MaxCallsPerTurn; calls++ {
		reply, err := a.llm.Next(ctx, System(a.clk.Now()), c.Messages, Tools)
		if err != nil {
			c.Messages = c.Messages[:rollbackTo]
			c.Status = StatusIdle
			if serr := a.convs.Save(context.WithoutCancel(ctx), c); serr != nil {
				a.abort(ctx, c.ID, StatusIdle)
			}
			return View{}, fmt.Errorf("%w: %w", ErrLLM, err)
		}
		switch reply.StopReason {
		case StopToolUse:
		case StopRefusal:
			c.Messages = append(c.Messages, reply.Raw)
			return a.finish(ctx, s, c, StatusIdle, noticeRefusal)
		case StopMaxTokens:
			// A truncated reply may carry half-written tool calls with no results, which
			// would make the history invalid. Drop it.
			return a.finish(ctx, s, c, StatusIdle, noticeTruncated)
		default:
			c.Messages = append(c.Messages, reply.Raw)
			return a.finish(ctx, s, c, StatusIdle, "")
		}
		c.Messages = append(c.Messages, reply.Raw)

		var pending []pendingResult
		var approvals []ToolUse
		for _, use := range reply.ToolUses {
			if RequiresApproval(use.Name) {
				approvals = append(approvals, use)
				pending = append(pending, pendingResult{ToolUseID: use.ID, Pending: true})
				continue
			}
			out, isErr := a.exec.Execute(ctx, s.Principal, use.Name, use.Input)
			pending = append(pending, pendingResult{ToolUseID: use.ID, Content: out, IsError: isErr})
		}
		if len(approvals) > 0 {
			if _, err := a.convs.AddActions(ctx, c.ID, approvals); err != nil {
				a.abort(ctx, c.ID, StatusIdle)
				return View{}, err
			}
			c.PendingResults = make([]json.RawMessage, len(pending))
			for i, p := range pending {
				c.PendingResults[i] = mustJSON(p)
			}
			return a.finish(ctx, s, c, StatusAwaitingApproval, "")
		}
		results := make([]ToolResult, len(pending))
		for i, p := range pending {
			results[i] = ToolResult{ToolUseID: p.ToolUseID, Content: p.Content, IsError: p.IsError}
		}
		c.Messages = append(c.Messages, a.llm.ToolResults(results)...)
	}
	return a.finish(ctx, s, c, StatusIdle, noticeTurnLimit)
}
