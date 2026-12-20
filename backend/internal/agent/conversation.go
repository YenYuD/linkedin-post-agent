package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/id"
)

const (
	StatusIdle             = "idle"
	StatusRunning          = "running"
	StatusAwaitingApproval = "awaiting_approval"

	ActionPending  = "pending"
	ActionApproved = "approved"
	ActionRejected = "rejected"
)

var (
	ErrNotFound         = errors.New("not found")
	ErrBusy             = errors.New("conversation is busy")
	ErrAwaitingApproval = errors.New("conversation is awaiting approval")
	ErrAlreadyDecided   = errors.New("action already decided")
)

type Conversation struct {
	ID             string
	SessionID      string
	Messages       []json.RawMessage
	PendingResults []json.RawMessage
	Status         string
	UpdatedAt      time.Time
}

type Action struct {
	ID             string          `json:"id"`
	ConversationID string          `json:"-"`
	ToolUseID      string          `json:"-"`
	ToolName       string          `json:"tool_name"`
	Input          json.RawMessage `json:"input"`
	Seq            int             `json:"-"`
	Status         string          `json:"status"`
	RejectReason   string          `json:"reject_reason,omitempty"`
}

type Conversations struct {
	db  *sql.DB
	clk clock.Clock
}

func NewConversations(db *sql.DB, clk clock.Clock) *Conversations {
	return &Conversations{db: db, clk: clk}
}

func (cs *Conversations) now() time.Time { return cs.clk.Now().UTC().Truncate(time.Microsecond) }

const convColumns = `id, session_id, messages_json, pending_results_json, status, updated_at`

func scanConv(row *sql.Row) (Conversation, error) {
	var c Conversation
	var msgs, pending string
	err := row.Scan(&c.ID, &c.SessionID, &msgs, &pending, &c.Status, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	if err := json.Unmarshal([]byte(msgs), &c.Messages); err != nil {
		return Conversation{}, err
	}
	if err := json.Unmarshal([]byte(pending), &c.PendingResults); err != nil {
		return Conversation{}, err
	}
	c.UpdatedAt = c.UpdatedAt.UTC()
	return c, nil
}

func (cs *Conversations) Create(ctx context.Context, sessionID string) (Conversation, error) {
	now := cs.now()
	return scanConv(cs.db.QueryRowContext(ctx, `INSERT INTO conversations (id, session_id, status, created_at, updated_at)
		VALUES ($1, $2, 'idle', $3, $3) RETURNING `+convColumns, id.New(), sessionID, now))
}

func (cs *Conversations) Get(ctx context.Context, sessionID, id string) (Conversation, error) {
	return scanConv(cs.db.QueryRowContext(ctx, `SELECT `+convColumns+` FROM conversations WHERE id = $1 AND session_id = $2`, id, sessionID))
}

// Latest returns the session's most recently created conversation.
func (cs *Conversations) Latest(ctx context.Context, sessionID string) (Conversation, error) {
	return scanConv(cs.db.QueryRowContext(ctx, `SELECT `+convColumns+` FROM conversations
		WHERE session_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, sessionID))
}

// Begin atomically moves the conversation from `from` to running, so only one turn
// runs at a time.
func (cs *Conversations) Begin(ctx context.Context, sessionID, id, from string) (Conversation, error) {
	c, err := scanConv(cs.db.QueryRowContext(ctx, `UPDATE conversations SET status = 'running', updated_at = $4
		WHERE id = $1 AND session_id = $2 AND status = $3 RETURNING `+convColumns, id, sessionID, from, cs.now()))
	if !errors.Is(err, ErrNotFound) {
		return c, err
	}
	cur, err := cs.Get(ctx, sessionID, id)
	if err != nil {
		return Conversation{}, err
	}
	switch cur.Status {
	case StatusRunning:
		return Conversation{}, ErrBusy
	case StatusAwaitingApproval:
		return Conversation{}, ErrAwaitingApproval
	default:
		return Conversation{}, ErrBusy
	}
}

func (cs *Conversations) Save(ctx context.Context, c Conversation) error {
	msgs, err := json.Marshal(nonNil(c.Messages))
	if err != nil {
		return err
	}
	pending, err := json.Marshal(nonNil(c.PendingResults))
	if err != nil {
		return err
	}
	res, err := cs.db.ExecContext(ctx, `UPDATE conversations SET messages_json = $2, pending_results_json = $3, status = $4, updated_at = $5
		WHERE id = $1`, c.ID, string(msgs), string(pending), c.Status, cs.now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func nonNil(m []json.RawMessage) []json.RawMessage {
	if m == nil {
		return []json.RawMessage{}
	}
	return m
}

func (cs *Conversations) Abort(ctx context.Context, id, status string) error {
	_, err := cs.db.ExecContext(ctx, `UPDATE conversations SET status = $2, updated_at = $3 WHERE id = $1`, id, status, cs.now())
	return err
}

const actionColumns = `a.id, a.conversation_id, a.tool_use_id, a.tool_name, a.input_json, a.seq, a.status, a.reject_reason`

type rowScanner interface{ Scan(...any) error }

func scanAction(s rowScanner) (Action, error) {
	var a Action
	var input string
	if err := s.Scan(&a.ID, &a.ConversationID, &a.ToolUseID, &a.ToolName, &input, &a.Seq, &a.Status, &a.RejectReason); err != nil {
		return Action{}, err
	}
	a.Input = json.RawMessage(input)
	return a, nil
}

func (cs *Conversations) AddActions(ctx context.Context, convID string, uses []ToolUse) ([]Action, error) {
	tx, err := cs.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := cs.now()
	acts := make([]Action, len(uses))
	for i, u := range uses {
		a := Action{ID: id.New(), ConversationID: convID, ToolUseID: u.ID, ToolName: u.Name, Input: u.Input, Seq: i, Status: ActionPending}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pending_actions (id, conversation_id, tool_use_id, tool_name, input_json, seq, status, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, 'pending', $7)`, a.ID, convID, u.ID, u.Name, string(u.Input), i, now); err != nil {
			return nil, err
		}
		acts[i] = a
	}
	return acts, tx.Commit()
}

func (cs *Conversations) GetAction(ctx context.Context, sessionID, actionID string) (Action, error) {
	a, err := scanAction(cs.db.QueryRowContext(ctx, `SELECT `+actionColumns+` FROM pending_actions a
		JOIN conversations c ON c.id = a.conversation_id WHERE a.id = $1 AND c.session_id = $2`, actionID, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	return a, err
}

func (cs *Conversations) DecideAction(ctx context.Context, actionID string, approve bool, reason string) error {
	status := ActionRejected
	if approve {
		status = ActionApproved
		reason = ""
	}
	res, err := cs.db.ExecContext(ctx, `UPDATE pending_actions SET status = $2, reject_reason = $3, decided_at = $4
		WHERE id = $1 AND status = 'pending'`, actionID, status, reason, cs.now())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrAlreadyDecided
	}
	return nil
}

func (cs *Conversations) ActionsFor(ctx context.Context, convID string) ([]Action, error) {
	rows, err := cs.db.QueryContext(ctx, `SELECT `+actionColumns+` FROM pending_actions a WHERE a.conversation_id = $1 ORDER BY a.created_at, a.seq`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Action
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ResetRunning frees conversations left running by a crash or restart. Call it on
// startup, before serving requests.
func (cs *Conversations) ResetRunning(ctx context.Context) (int, error) {
	res, err := cs.db.ExecContext(ctx, `UPDATE conversations SET status = 'idle', updated_at = $1 WHERE status = 'running'`, cs.now())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
