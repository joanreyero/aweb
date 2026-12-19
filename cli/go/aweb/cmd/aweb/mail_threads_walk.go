package main

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/awebai/aw/aweb/awid"
)

// threadWalkPages bounds the walk of the unread inbox for one page of
// threads: 10 pages of 200 rows. A thread whose unread mail the walk did not
// all see is read whole.
const threadWalkPages = 10

// adjustVisibleThreadSummaries gives each row of plain `aweb mail threads`
// (without --state) the unread count and the last line that a reader of the
// whole thread sees (applyVisibleThreadSummary): an agent's parent line is
// not unread, and never the last line. It reads as little as that needs
// (Task task-hermione-86):
//   - a row needs work when it has unread mail, or its last line looks like
//     a line, as before;
//   - its unread lines are counted from one walk of the reader's unread
//     inbox, read as rows (walkUnreadRows), which stops when each row's
//     unread_count is accounted for;
//   - a last line that looks like a line is replaced from the thread's
//     newest mails, read as rows, newest first, a few threads at a time;
//   - a thread is read whole, as before, when the person cannot be known
//     without it, the walk did not see all its unread mail, a mail of it is
//     encrypted (a row cannot be read), or its last line is empty.
//
// The rows are read with no identity check, as `inbox --count-only` reads
// them: what is a line is decided by the mail's key and its sender, as for a
// whole read, and each check of a whole read costs a request. The counts and
// last lines are those of the whole reads (TestThreadSummariesWalkMatchesWholeReads).
func adjustVisibleThreadSummaries(ctx context.Context, c messaging, resp *awid.ConversationsResponse) {
	rows := rowsToAdjust(resp)
	if len(rows) == 0 {
		return
	}
	personID := c.threadPersonID(ctx)
	if personID == "" {
		// The person may be named only by a question in the thread.
		adjustByWholeReads(ctx, c, rows)
		return
	}
	reader := c.identity()
	walked := walkUnreadLines(ctx, c, rows, personID, reader)
	var whole, newest []*awid.ConversationItem
	for _, row := range rows {
		counted, ok := walked[row.ConversationID]
		switch {
		case row.UnreadCount > 0 && (!ok || counted.unread < row.UnreadCount || counted.unreadable):
			whole = append(whole, row)
		case strings.TrimSpace(row.LastMessagePreview) == "" && row.UnreadCount > 0:
			// An encrypted last mail has no preview, and may be a line.
			whole = append(whole, row)
		case looksLikeHiddenLine(row.LastMessagePreview):
			newest = append(newest, row)
		}
	}
	lasts := readLastMessagesRows(ctx, c, newest, personID)
	for _, row := range rows {
		if slices.Contains(whole, row) {
			continue
		}
		last, needed := lasts[row]
		if needed && last == nil {
			whole = append(whole, row)
			continue
		}
		if counted := walked[row.ConversationID]; counted != nil {
			subtractHiddenUnread(row, counted.hidden)
		}
		if needed && last.lastIsLine {
			setLastMessage(row, last.message)
		}
	}
	adjustByWholeReads(ctx, c, whole)
}

// lastRowsReads is how many threads' newest mails are read at once. They are
// read as rows, with no identity check, so no state of the client is written.
const lastRowsReads = 8

// readLastMessagesRows reads the newest mails of each row's thread
// (readLastMessageRows), lastRowsReads at a time. A row whose last line it
// cannot settle maps to nil.
func readLastMessagesRows(ctx context.Context, c messaging, rows []*awid.ConversationItem, personID string) map[*awid.ConversationItem]*lastMessageRows {
	out := make(map[*awid.ConversationItem]*lastMessageRows, len(rows))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, lastRowsReads)
	for _, row := range rows {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			last, ok := readLastMessageRows(ctx, c, row.ConversationID, personID)
			if !ok {
				last = nil
			}
			mu.Lock()
			out[row] = last
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// rowsToAdjust are the rows of a page that may hold a hidden line: those with
// unread mail, and those whose last line looks like a line.
func rowsToAdjust(resp *awid.ConversationsResponse) []*awid.ConversationItem {
	var rows []*awid.ConversationItem
	for i := range resp.Conversations {
		thread := &resp.Conversations[i]
		if thread.ConversationID == "" {
			continue
		}
		if !looksLikeHiddenLine(thread.LastMessagePreview) && thread.UnreadCount == 0 {
			continue
		}
		rows = append(rows, thread)
	}
	return rows
}

// adjustByWholeReads is the whole read of each row's thread, one after
// another: what plain `mail threads` did for each row before the walk, and
// what it still does for a row that the walk cannot settle.
func adjustByWholeReads(ctx context.Context, c messaging, rows []*awid.ConversationItem) {
	reader := c.identity()
	for _, row := range rows {
		messages, _, err := readThread(ctx, c, row.ConversationID, row)
		if err != nil {
			continue
		}
		applyVisibleThreadSummary(row, messages, c.threadPersonID(ctx), reader)
	}
}

// looksLikeHiddenLine reports whether a last line, as the service shows it,
// may be a line that a reader hides. Only the mail itself says whether it is.
func looksLikeHiddenLine(preview string) bool {
	_, _, looksLikeParent := parseParentLine(preview)
	return looksLikeParent
}

// hidesLine reports whether a reader of the whole thread hides msg: the test
// of applyVisibleThreadSummary for its last line.
func hidesLine(msg awid.InboxMessage, personID string) bool {
	return isAgentParentLine(msg, personID)
}

// hidesUnread reports whether a reader of the whole thread leaves msg out of
// the unread count: the test of applyVisibleThreadSummary for each mail.
func hidesUnread(msg awid.InboxMessage, personID string, reader threadIdentity) bool {
	return msg.ReadAt == nil && !isMessageFrom(msg, reader) && hidesLine(msg, personID)
}

// subtractHiddenUnread takes hidden unread lines from a row's unread count,
// as applyVisibleThreadSummary does.
func subtractHiddenUnread(row *awid.ConversationItem, hidden int) {
	if hidden <= 0 {
		return
	}
	if row.UnreadCount > hidden {
		row.UnreadCount -= hidden
	} else {
		row.UnreadCount = 0
	}
}

// setLastMessage makes last, or nothing when it is nil, a row's last line,
// as applyVisibleThreadSummary does.
func setLastMessage(row *awid.ConversationItem, last *awid.InboxMessage) {
	if last == nil {
		row.LastMessagePreview = ""
		return
	}
	row.LastMessageAt = last.CreatedAt
	row.LastMessageFrom = firstNonEmpty(last.FromAlias, last.FromAddress, last.FromStableID, last.FromDID)
	row.LastMessagePreview = strings.TrimSpace(last.Body)
}

// unreadLines is what the walk saw of one thread's unread mail.
type unreadLines struct {
	unread, hidden int
	// unreadable: a row of it is encrypted, so the walk cannot tell a line.
	unreadable bool
}

// walkUnreadLines counts, for each row with unread mail, its unread mails and
// the hidden lines among them, from one walk of the reader's unread inbox. It
// stops when each row's unread_count is accounted for. A thread that is not
// in the answer, or with fewer unread mails than its row says, was not all
// seen; on an error nothing is.
func walkUnreadLines(ctx context.Context, c messaging, rows []*awid.ConversationItem, personID string, reader threadIdentity) map[string]*unreadLines {
	want := map[string]int{}
	for _, row := range rows {
		if row.UnreadCount > 0 {
			want[row.ConversationID] = row.UnreadCount
		}
	}
	walked := map[string]*unreadLines{}
	if len(want) == 0 {
		return walked
	}
	left := len(want)
	_, err := walkUnreadRows(ctx, c.Client, threadWalkPages, func(msg awid.InboxMessage) bool {
		need, ok := want[msg.ConversationID]
		if !ok {
			return true
		}
		counted := walked[msg.ConversationID]
		if counted == nil {
			counted = &unreadLines{}
			walked[msg.ConversationID] = counted
		}
		counted.unread++
		if awid.StoredRowEncrypted(msg.ContentMode, msg.MessageVersion, msg.Encrypted) {
			counted.unreadable = true
		} else if hidesUnread(msg, personID, reader) {
			counted.hidden++
		}
		if counted.unread == need {
			left--
		}
		return left > 0
	})
	if err != nil {
		return map[string]*unreadLines{}
	}
	return walked
}

// lastMessageRows is what the newest mails of a thread say of its last line.
type lastMessageRows struct {
	// lastIsLine: the thread's last mail is a line that a reader hides.
	lastIsLine bool
	// message is the newest mail that is no such line; nil when every mail is
	// one.
	message *awid.InboxMessage
}

// readLastMessageRows reads a thread's mail as rows, newest first, in pages
// of 50, until its newest mail that a reader does not hide. ok is false when
// it cannot settle the last line that way: the thread cannot be read, or a
// row on the way is encrypted.
func readLastMessageRows(ctx context.Context, c messaging, conversationID, personID string) (*lastMessageRows, bool) {
	cursor := ""
	seen := map[string]bool{}
	out := &lastMessageRows{}
	first := true
	for {
		path := "/v1/messages/conversations/" + url.PathEscape(conversationID) + "?limit=50&order=desc"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var page awid.InboxResponse
		if err := c.Get(ctx, path, &page); err != nil {
			return nil, false
		}
		for i := range page.Messages {
			msg := page.Messages[i]
			if awid.StoredRowEncrypted(msg.ContentMode, msg.MessageVersion, msg.Encrypted) {
				return nil, false
			}
			hidden := hidesLine(msg, personID)
			if first {
				first = false
				if !hidden {
					return out, true
				}
				out.lastIsLine = true
				continue
			}
			if !hidden {
				out.message = &msg
				return out, true
			}
		}
		if !page.HasMore {
			return out, !first
		}
		cursor = strings.TrimSpace(page.NextCursor)
		if cursor == "" || seen[cursor] {
			return nil, false
		}
		seen[cursor] = true
	}
}
