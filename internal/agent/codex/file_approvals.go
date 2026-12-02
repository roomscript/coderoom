package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

type fileApprovalIdentity struct {
	ThreadID string `json:"threadId"`
	TurnID   string `json:"turnId"`
	ItemID   string `json:"itemId"`
}

func (id fileApprovalIdentity) valid() bool {
	return id.ThreadID != "" && id.TurnID != "" && id.ItemID != ""
}

// Only the stdout reader accesses this cache. Queued approvals own a copy, so
// subsequent notifications and cleanup cannot change a pending prompt.
func (c *Client) trackFileApprovalEvidence(msg rpcEnvelope) {
	switch msg.Method {
	case methodTurnCompleted, methodTurnFailed:
		c.approvals.files = nil
	case methodItemStarted, methodItemCompleted:
		var p struct {
			fileApprovalIdentity
			Item fileChangeItem `json:"item"`
		}
		if json.Unmarshal(msg.Params, &p) != nil {
			return
		}
		p.ItemID = p.Item.ID
		if !p.valid() {
			return
		}
		delete(c.approvals.files, p.fileApprovalIdentity)
		if msg.Method == methodItemStarted && p.Item.Type == "fileChange" {
			if c.approvals.files == nil {
				c.approvals.files = make(map[fileApprovalIdentity][]fileUpdateChange)
			}
			c.approvals.files[p.fileApprovalIdentity] = p.Item.Changes
		}
	}
}

func fileApprovalTargets(changes []fileUpdateChange) ([]string, bool) {
	if len(changes) == 0 {
		return nil, false
	}
	var paths []string
	for _, change := range changes {
		if !validFileApprovalTarget(change.Path) {
			return nil, false
		}
		switch change.Kind.Type {
		case "add", "delete":
			if change.Kind.MovePath != nil {
				return nil, false
			}
		case "update":
		default:
			return nil, false
		}
		paths = append(paths, change.Path)
		if destination := change.Kind.MovePath; destination != nil {
			if !validFileApprovalTarget(*destination) {
				return nil, false
			}
			paths = append(paths, *destination)
		}
	}
	return paths, true
}

func validFileApprovalTarget(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, '\x00')
}
