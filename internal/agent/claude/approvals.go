package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/roomscript/coderoom/internal/agent"
)

const (
	// declineMessage covers human choices and adapter fallbacks without
	// attributing every refusal to the user.
	declineMessage = "coderoom declined this action."
	// askInReplyMessage denies AskUserQuestion, which is disallowed but
	// handled in case it still arrives.
	askInReplyMessage = "Ask the question in your reply; the user will answer in the room."
	// selfTurnMessage denies tools in a turn Claude started on its own: the
	// room sees the participant as idle, so nobody could judge the request.
	selfTurnMessage = "Tools are not available in a turn the user did not start."
)

var (
	allOptions    = []agent.ApprovalOption{agent.OptionAccept, agent.OptionAcceptForSession, agent.OptionDecline, agent.OptionCancel}
	acceptDecline = []agent.ApprovalOption{agent.OptionAccept, agent.OptionDecline}
)

// permissionRequest is a can_use_tool request waiting for a decision. ctx
// ends when Claude withdraws the request or its turn ends; the listener then
// stops waiting and no answer is sent.
type permissionRequest struct {
	ctx       context.Context //nolint:containedctx // per-request lifetime, handed to the worker with the request
	requestID string
	tool      canUseTool
	bashCwd   string // shell cwd the Bash hook reported for this call, or ""
}

// approvalTurn scopes pending requests to the turn that sent them. Stdout
// reader goroutine only.
type approvalTurn struct {
	ctx     context.Context //nolint:containedctx // parent of the turn's request contexts
	cancel  context.CancelFunc
	pending map[string]context.CancelFunc // by request_id
	bashCwd map[string]string             // by tool_use_id, from the Bash hook until its can_use_tool
}

// newApprovalTurn opens the scope for the next turn's requests.
func (c *Client) newApprovalTurn() {
	ctx, cancel := context.WithCancel(c.lifecycle.ctx)
	c.approvals.turn = approvalTurn{
		ctx: ctx, cancel: cancel, pending: map[string]context.CancelFunc{}, bashCwd: map[string]string{},
	}
}

// answerHookCallback records the cwd from the Bash hook for the call's
// can_use_tool and answers at once. The answer is neutral whatever the input:
// the hook observes and never changes what Claude does.
func (c *Client) answerHookCallback(requestID string, body json.RawMessage) {
	var hook hookCallback
	_ = json.Unmarshal(body, &hook)
	if hook.CallbackID != bashCwdHookID {
		_ = c.writeJSON(newControlError(requestID, "unknown hook callback: "+hook.CallbackID))
		return
	}
	// Both carry the call's id (E15); a mismatch leaves the call without a cwd.
	if id := hook.Input.ToolUseID; id != "" && id == hook.ToolUseID && filepath.IsAbs(hook.Input.Cwd) {
		c.approvals.turn.bashCwd[id] = hook.Input.Cwd
	}
	_ = c.writeJSON(newControlSuccess(requestID, struct{}{}))
}

// takeBashCwd returns the hook cwd for a call and forgets it, so it is never
// used for another request.
func (c *Client) takeBashCwd(toolUseID string) string {
	cwd := c.approvals.turn.bashCwd[toolUseID]
	delete(c.approvals.turn.bashCwd, toolUseID)
	return cwd
}

// endApprovalTurn withdraws the turn's requests that are still pending and
// opens the scope for the next turn.
func (c *Client) endApprovalTurn() {
	c.approvals.turn.cancel()
	c.approvals.denied.clear()
	c.newApprovalTurn()
}

// queuePermission answers what needs no decision and queues the rest for the
// approval worker, so the stdout reader never waits on a listener.
func (c *Client) queuePermission(requestID string, tool canUseTool) {
	bashCwd := c.takeBashCwd(tool.ToolUseID)
	if tool.ToolName == "AskUserQuestion" {
		_ = c.writeJSON(newControlSuccess(requestID, permissionDeny{Behavior: "deny", Message: askInReplyMessage}))
		return
	}
	if c.currentOwner() == ownerSelf {
		_ = c.writeJSON(newControlSuccess(requestID, permissionDeny{Behavior: "deny", Message: selfTurnMessage}))
		c.queue.push(logMessage("claude: denied " + tool.ToolName + " in a turn the agent started on its own"))
		return
	}
	ctx, cancel := context.WithCancel(c.approvals.turn.ctx)
	c.approvals.turn.pending[requestID] = cancel
	c.approvals.queue.push(permissionRequest{ctx: ctx, requestID: requestID, tool: tool, bashCwd: bashCwd})
}

// withdrawPermission handles control_cancel_request: Claude no longer waits
// for the answer.
func (c *Client) withdrawPermission(requestID string) {
	if cancel, ok := c.approvals.turn.pending[requestID]; ok {
		cancel()
		delete(c.approvals.turn.pending, requestID)
	}
}

// runApprovals answers queued permission requests one at a time, in order.
// Withdrawn requests are dropped without asking. It exits when the queue
// closes (process exit) or the client stops.
func (c *Client) runApprovals() {
	defer close(c.approvals.done)
	for {
		p, ok := c.approvals.queue.pop()
		if !ok || c.lifecycle.ctx.Err() != nil {
			return
		}
		if p.ctx.Err() != nil {
			continue
		}
		req := approvalRequestFor(p.tool, p.bashCwd)
		req.Details.RequestID = p.requestID
		choice := c.decide(p.ctx, req)
		if p.ctx.Err() != nil {
			continue
		}
		c.answerPermission(p, choice)
	}
}

func (c *Client) answerPermission(p permissionRequest, choice agent.ApprovalOption) {
	resp := c.permissionResponse(p.tool, choice)
	if _, deny := resp.(permissionDeny); deny {
		// Recorded before the answer is written, so before the tool result.
		c.approvals.denied.add(p.tool.ToolUseID)
	}
	if err := c.writeJSON(newControlSuccess(p.requestID, resp)); err != nil && c.lifecycle.ctx.Err() == nil {
		c.queue.push(logMessage("claude: approval response failed: " + err.Error()))
	}
}

// decide asks the listener. Anything but a valid choice declines. A request
// withdrawn while the listener waits is not logged: nothing was declined.
func (c *Client) decide(ctx context.Context, req agent.ApprovalRequest) agent.ApprovalOption {
	l := c.approvals.listener
	if l == nil {
		c.queue.push(logMessage("claude: " + agent.ApprovalPrompt(req) + " (auto-decline: no approval listener configured)"))
		return agent.OptionDecline
	}
	decision, err := l.Decide(ctx, req)
	if err != nil {
		if ctx.Err() == nil {
			c.queue.push(logMessage(fmt.Sprintf("claude: %s (auto-decline: approval listener error: %v)", agent.ApprovalPrompt(req), err)))
		}
		return agent.OptionDecline
	}
	if !slices.Contains(req.Options, decision.Choice) {
		c.queue.push(logMessage(fmt.Sprintf("claude: %s (auto-decline: invalid listener choice %q)", agent.ApprovalPrompt(req), decision.Choice)))
		return agent.OptionDecline
	}
	return decision.Choice
}

// deniedTools holds the tool calls coderoom denied, so their results read as
// declined rather than failed. The tool result cannot tell: its text is our
// deny message, or Claude's own wording when the deny interrupts the turn.
// Written by the approval worker, read by the stdout reader.
type deniedTools struct {
	mu  sync.Mutex
	ids map[string]bool
}

func newDeniedTools() *deniedTools {
	return &deniedTools{ids: map[string]bool{}}
}

func (t *deniedTools) add(toolUseID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ids[toolUseID] = true
}

// take reports whether the call was denied and forgets it.
func (t *deniedTools) take(toolUseID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	denied := t.ids[toolUseID]
	delete(t.ids, toolUseID)
	return denied
}

func (t *deniedTools) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.ids)
}

// permissionResponse maps a choice to the can_use_tool response.
func (c *Client) permissionResponse(tool canUseTool, choice agent.ApprovalOption) any {
	switch choice {
	case agent.OptionAccept:
		return permissionAllow{Behavior: "allow", UpdatedInput: inputOrEmpty(tool.Input)}
	case agent.OptionAcceptForSession:
		perms := sessionScoped(tool.PermissionSuggestions)
		if len(perms) == 0 {
			c.queue.push(logMessage("claude: no session rule offered for " + tool.ToolName + "; accepted once"))
		}
		return permissionAllow{Behavior: "allow", UpdatedInput: inputOrEmpty(tool.Input), UpdatedPermissions: perms}
	case agent.OptionCancel:
		return permissionDeny{Behavior: "deny", Message: declineMessage, Interrupt: true}
	default:
		return permissionDeny{Behavior: "deny", Message: declineMessage}
	}
}

// sessionScoped rewrites Claude's permission suggestions to last only for
// this process. Claude often suggests localSettings, which would write a
// rule into the user's project.
func sessionScoped(suggestions []json.RawMessage) []json.RawMessage {
	var out []json.RawMessage
	for _, s := range suggestions {
		var fields map[string]json.RawMessage
		if json.Unmarshal(s, &fields) != nil {
			continue
		}
		fields["destination"] = json.RawMessage(`"session"`)
		b, err := json.Marshal(fields)
		if err != nil {
			continue
		}
		out = append(out, b)
	}
	return out
}

func inputOrEmpty(input json.RawMessage) json.RawMessage {
	if isJSONNull(input) {
		return json.RawMessage(`{}`)
	}
	return input
}

// approvalRequestFor builds the user-facing request for a tool call. bashCwd
// is the cwd Claude reported for a Bash call, or "" when it reported none.
func approvalRequestFor(tool canUseTool, bashCwd string) agent.ApprovalRequest {
	req := displayApprovalRequestFor(tool)
	raw, _ := json.Marshal(tool)
	if len(tool.Raw) != 0 {
		raw = append(json.RawMessage(nil), tool.Raw...)
	}
	req.Details = agent.ApprovalDetails{Backend: "claude", Tool: tool.ToolName, Raw: raw}
	switch tool.ToolName {
	case "Bash":
		var in bashInput
		if json.Unmarshal(tool.Input, &in) == nil {
			req.Details.Operation = agent.CommandOperation{Command: in.Command, Cwd: bashCwd}
			req.Presentation.Explanation = in.Description
		}
	case "Read", "Write", "Edit":
		var in fileInput
		if json.Unmarshal(tool.Input, &in) == nil && in.FilePath != "" && strings.HasPrefix(in.FilePath, "/") {
			req.Details.Operation = agent.FileOperation{
				Paths: []string{in.FilePath}, Write: tool.ToolName != "Read", AllTargetsKnown: true,
				ProposedChanges: proposedFileChanges(tool.ToolName, tool.Input, in.FilePath),
			}
		}
	case "WebFetch":
		var in struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(tool.Input, &in) == nil {
			// WebFetch can follow redirects without exposing the next URL.
			req.Details.Operation = agent.HTTPOperation{Method: "GET", URL: in.URL, FollowsRedirects: true}
		}
	}
	return approvalPresentation(req, tool)
}

func approvalPresentation(req agent.ApprovalRequest, tool canUseTool) agent.ApprovalRequest {
	if req.Kind == agent.ApprovalPermissions {
		req.Presentation.Summary = "Tool: " + tool.ToolName
		if tool.ToolName == "ExitPlanMode" {
			req.Presentation.Summary = "Plan approval"
		}
		req.Presentation.Evidence = toolApprovalDisplayEvidence(tool)
	} else {
		req.Presentation.Evidence = supplementalApprovalEvidence(tool, req.Details.Operation)
	}
	return req
}

func supplementalApprovalEvidence(tool canUseTool, operation agent.Operation) string {
	switch operation := operation.(type) {
	case agent.CommandOperation:
		return additionalToolEvidence(tool.Input, "command", "description")
	case agent.FileOperation:
		fields := []string{"file_path"}
		if len(operation.ProposedChanges) > 0 {
			if tool.ToolName == "Write" {
				fields = append(fields, "content")
			} else {
				fields = append(fields, "old_string", "new_string", "replace_all")
			}
		}
		return additionalToolEvidence(tool.Input, fields...)
	default:
		return toolApprovalDisplayEvidence(tool)
	}
}

func additionalToolEvidence(input json.RawMessage, renderedFields ...string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return "Input (unparsed):\n" + string(input)
	}
	for _, field := range renderedFields {
		delete(fields, field)
	}
	if len(fields) == 0 {
		return ""
	}
	extra, _ := json.MarshalIndent(fields, "", "  ")
	return "Additional input:\n" + string(extra)
}

func toolApprovalDisplayEvidence(tool canUseTool) string {
	if tool.ToolName == "ExitPlanMode" {
		var in struct {
			Plan *string `json:"plan"`
		}
		if json.Unmarshal(tool.Input, &in) == nil && in.Plan != nil {
			text := "Plan:\n" + *in.Plan
			var fields map[string]json.RawMessage
			if json.Unmarshal(tool.Input, &fields) == nil {
				delete(fields, "plan")
				if len(fields) > 0 {
					extra, _ := json.MarshalIndent(fields, "", "  ")
					text += "\nAdditional input:\n" + string(extra)
				}
			}
			return text
		}
	}
	var input bytes.Buffer
	if isJSONNull(tool.Input) {
		return "Tool: " + tool.ToolName + "\nTool input unavailable."
	}
	if json.Indent(&input, tool.Input, "", "  ") != nil {
		return "Tool: " + tool.ToolName + "\nInput (unparsed):\n" + string(tool.Input)
	}
	return "Tool: " + tool.ToolName + "\nInput:\n" + input.String()
}

// The request describes a write or replacement, not a completed filesystem
// change. Do not infer creation, line numbers, or other file contents.
func proposedFileChanges(tool string, raw json.RawMessage, path string) []agent.FileChange {
	var in struct {
		Content    *string `json:"content"`
		OldString  *string `json:"old_string"`
		NewString  *string `json:"new_string"`
		ReplaceAll bool    `json:"replace_all"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	switch {
	case tool == "Write" && in.Content != nil:
		return []agent.FileChange{{Path: path, ChangeKind: "write", Diff: *in.Content}}
	case tool == "Edit" && in.OldString != nil && in.NewString != nil:
		var diff strings.Builder
		if in.ReplaceAll {
			diff.WriteString("@@ replace all matching occurrences @@\n")
		} else {
			diff.WriteString("@@ replace matching occurrence @@\n")
		}
		writePrefixedLines(&diff, "-", *in.OldString)
		writePrefixedLines(&diff, "+", *in.NewString)
		return []agent.FileChange{{Path: path, ChangeKind: "update", Diff: diff.String()}}
	default:
		return nil
	}
}

func displayApprovalRequestFor(tool canUseTool) agent.ApprovalRequest {
	switch tool.ToolName {
	case "Bash":
		return agent.ApprovalRequest{Kind: agent.ApprovalCommandExecution, Options: allOptions}
	case "Write", "Edit", "NotebookEdit":
		return agent.ApprovalRequest{Kind: agent.ApprovalFileChange, Options: allOptions}
	default:
		return agent.ApprovalRequest{Kind: agent.ApprovalPermissions, Options: acceptDecline}
	}
}
