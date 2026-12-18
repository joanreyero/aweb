package main

import (
	"context"
	"strings"
	"unicode"

	"github.com/awebai/aw/aweb/awid"
)

const parentLinePrefix = "parent: "

// validateParentFlag checks the value of --parent: it must be "none" or a
// lowercase UUID in the form the client prints a conversation ID.
func validateParentFlag(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "none" || conversationUUID.MatchString(v) {
		return v, nil
	}
	return "", usage("--parent must be a lowercase conversation UUID or \"none\", got %q", raw)
}

// parentLineBody formats the wire body of a parent line.
func parentLineBody(parent string) string {
	return parentLinePrefix + parent
}

// parseParentLine parses a mail body according to "The parent of a thread, v1":
// after any leading whitespace, the body must begin with the exact eight
// characters "parent: ". The value is the rest of the first line (CRLF treated
// as LF) with whitespace trimmed at both ends; later lines are dropped.
//
// isParentLine reports whether the body is a parent line at all (and therefore
// hidden as a non-message when sent by an agent). valid reports whether value
// is "none" or a lowercase conversation UUID; an invalid value sets nothing
// while the line remains hidden.
func parseParentLine(body string) (value string, valid bool, isParentLine bool) {
	trimmed := strings.TrimLeftFunc(body, unicode.IsSpace)
	rest, ok := strings.CutPrefix(trimmed, parentLinePrefix)
	if !ok {
		return "", false, false
	}
	rest = strings.ReplaceAll(rest, "\r\n", "\n")
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	v := strings.TrimSpace(rest)
	if v == "none" || conversationUUID.MatchString(v) {
		return v, true, true
	}
	return "", false, true
}

// isPersonSender reports whether msg was sent by personID.
func isPersonSender(msg awid.InboxMessage, personID string) bool {
	if personID == "" {
		return false
	}
	if msg.FromStableID == personID || msg.FromDID == personID {
		return true
	}
	if sender, _ := msg.SignedMailParties(); sender != "" && sender == personID {
		return true
	}
	return false
}

// isAgentParentLine reports whether msg is a hidden parent line sent by an
// agent. A person's mail starting with "parent: " is a normal message.
func isAgentParentLine(msg awid.InboxMessage, personID string) bool {
	if msg.DecryptError != "" || msg.ThreadAct() != nil {
		return false
	}
	if isPersonSender(msg, personID) {
		return false
	}
	_, _, ok := parseParentLine(msg.Body)
	return ok
}

// filterVisibleMessages returns messages with agent parent lines omitted,
// preserving order.
func filterVisibleMessages(messages []awid.InboxMessage, personID string) []awid.InboxMessage {
	out := make([]awid.InboxMessage, 0, len(messages))
	for _, msg := range messages {
		if isAgentParentLine(msg, personID) {
			continue
		}
		out = append(out, msg)
	}
	return out
}

// threadPersonID returns the stable ID (or DID) of the person associated with
// this messaging client, or "" when none can be established.
func (m messaging) threadPersonID(ctx context.Context) string {
	if m.person != nil {
		return m.identity().id()
	}
	if m.Home.Root == "" {
		return ""
	}
	who, err := executeWho(ctx, m.Home, "", teamServiceResolver)
	if err != nil || who.Outcome != "nearest_human" || who.HumanID == nil {
		return ""
	}
	return strings.TrimSpace(*who.HumanID)
}

// applyVisibleThreadSummary adjusts a conversation's unread count and last
// message summary when its full message list contains hidden agent parent
// lines.
func applyVisibleThreadSummary(item *awid.ConversationItem, messages []awid.InboxMessage, personID string) {
	if len(messages) == 0 {
		return
	}
	unreadHidden := 0
	for _, msg := range messages {
		if msg.ReadAt == nil && isAgentParentLine(msg, personID) {
			unreadHidden++
		}
	}
	if unreadHidden > 0 {
		if item.UnreadCount > unreadHidden {
			item.UnreadCount -= unreadHidden
		} else {
			item.UnreadCount = 0
		}
	}
	if !isAgentParentLine(messages[len(messages)-1], personID) {
		return
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if isAgentParentLine(messages[i], personID) {
			continue
		}
		last := messages[i]
		item.LastMessageAt = last.CreatedAt
		item.LastMessageFrom = firstNonEmpty(last.FromAlias, last.FromAddress, last.FromStableID, last.FromDID)
		if last.DecryptError != "" {
			item.LastMessagePreview = ""
		} else {
			item.LastMessagePreview = strings.TrimSpace(last.Body)
		}
		return
	}
	item.LastMessagePreview = ""
}
