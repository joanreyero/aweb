package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// The counts that an agent's home keeps of its threads (docs/mail-and-chat.md,
// "A thread's card"). To find the threads under a thread, a card and a resolve
// look at each thread with activity since it began. The row of a thread in the
// list says when its mail changed, but not all that the count needs, as a parent
// line without the typed field, or the person's message that is not answered. So
// a thread is read whole one time, and again when its row changed.

const (
	// keptThreadsFile is beside the agent's seat (standinghome.BesidePath): a
	// released client refuses a home that holds a name it does not know.
	keptThreadsFile = "counted-threads.json"
	// keptThreadLife is how long a count is kept with no new read: what the
	// row does not show, as a sender whose key was withdrawn, is seen after it.
	keptThreadLife = 24 * time.Hour
)

// settledAfter is how old a thread's newest activity is before its count is
// kept. A mail can be stored a moment after one with a later time, and then it
// does not change the row. A test of threads that were just made sets it.
var settledAfter = 2 * time.Minute

// threadMark is what a thread's row says of its mail. A new mail changes it,
// but a quiet line that the service points at for no key: `starting: ` and
// `thinking: ` count for nothing, and `state: read` only ends the turn on a
// message of the person, and no thread with such a message is kept.
type threadMark struct {
	LastMessageAt  string `json:"last_message_at"`
	NewestLineAt   string `json:"newest_line_at,omitempty"`
	FirstMessageID string `json:"first_message_id,omitempty"`
	Participants   string `json:"participants,omitempty"`
}

func markOf(row awid.ConversationItem) threadMark {
	return threadMark{row.LastMessageAt, row.NewestLineAt, row.FirstMessageID, strings.Join(row.ParticipantDIDs, " ")}
}

// activity is the time of the thread's newest mail or line that the row shows,
// or zero.
func (m threadMark) activity() time.Time {
	last, line := syncTime(m.LastMessageAt), syncTime(m.NewestLineAt)
	if line.After(last) {
		return line
	}
	return last
}

// keptThread is the count of a thread whose mail was read whole (countedThread)
// when its row was Row.
type keptThread struct {
	Row        threadMark   `json:"row"`
	ReadAt     time.Time    `json:"read_at"`
	WithPerson bool         `json:"with_person,omitempty"`
	Parent     string       `json:"parent,omitempty"`
	Began      time.Time    `json:"began"`
	Resolved   bool         `json:"resolved,omitempty"`
	Archived   bool         `json:"archived,omitempty"`
	Question   string       `json:"question,omitempty"`
	Task       string       `json:"task,omitempty"`
	Points     []string     `json:"points,omitempty"`
	Escape     threadEscape `json:"escape,omitzero"`
}

func (k keptThread) counted(id, title string) *countedThread {
	return &countedThread{id: id, title: title, parent: k.Parent, began: k.Began, resolved: k.Resolved, question: k.Question, task: k.Task, points: k.Points,
		personSide: personSide{escape: k.Escape, archived: k.Archived}}
}

// keepThread is what is kept of item, a thread that was read whole. ok is false
// when its count can change with no change of its row, or when what is kept would
// not give the same count again: a message of the person that waits, a state that
// cannot be told, a mail or a parent line that cannot be checked or decrypted
// now, and each thing of the count that keptThread has no field for.
func keepThread(item mailThreadItem, readAt time.Time) (kept keptThread, ok bool) {
	thread := item.counted
	if item.ConversationID == "" || item.Thread.unread || item.Thread.ParentCheck != nil || thread == nil || slices.ContainsFunc(item.mail, func(mail awid.InboxMessage) bool {
		return mail.DecryptError != "" || mail.VerificationStatus == awid.VerificationStale
	}) {
		return keptThread{}, false
	}
	same := *thread
	same.began = same.began.UTC()
	kept = keptThread{Row: markOf(item.ConversationItem), ReadAt: readAt, WithPerson: item.withPerson, Parent: same.parent, Began: same.began, Resolved: same.resolved,
		Archived: same.archived, Question: same.question, Task: same.task, Points: same.points, Escape: same.escape}
	return kept, reflect.DeepEqual(&same, kept.counted(same.id, same.title))
}

// keptThreads is the file. What another agent, another person or another build
// of the client counted is not taken.
type keptThreads struct {
	Client  string                `json:"client"`
	Agent   string                `json:"agent"`
	Person  string                `json:"person"`
	Threads map[string]keptThread `json:"threads"`
}

// threadCounts counts the threads that a walk finds, for one command.
type threadCounts struct {
	c      messaging
	person string
	now    time.Time
	// home is the root of the agent's seat, or "" where nothing is kept.
	home string
	kept keptThreads
	// read are the threads that this command read whole and that can be kept,
	// and newest is the newest activity that the service listed.
	read   map[string]keptThread
	newest time.Time
	// parents are the parents as the threads' own mail says them.
	parents map[string]string
}

// newThreadCounts is for a walk around the thread root, whose parent is parent.
// Only the seat of an agent with a record keeps counts, and only where the
// person is known.
func newThreadCounts(c messaging, person, root, parent string) *threadCounts {
	t := &threadCounts{c: c, person: person, now: time.Now(), read: map[string]keptThread{}, parents: map[string]string{root: parent}}
	t.kept = keptThreads{Client: strings.TrimSpace(displayVersion() + " " + commit), Agent: c.identity().id(), Person: person}
	if record, err := agentRecordOf(c.Home); err == nil && record != nil && person != "" {
		t.home = c.Home.Root
		t.kept.Threads = t.load()
	}
	return t
}

// load is what the file holds for this agent, person and client. A file that is
// not there, or that cannot be read, holds nothing: the threads are then read.
func (t *threadCounts) load() map[string]keptThread {
	var file keptThreads
	data, err := os.ReadFile(standinghome.BesidePath(t.home, keptThreadsFile))
	if err != nil || json.Unmarshal(data, &file) != nil || file.Client != t.kept.Client || file.Agent != t.kept.Agent || file.Person != t.kept.Person {
		return nil
	}
	maps.DeleteFunc(file.Threads, func(_ string, kept keptThread) bool {
		age := t.now.Sub(kept.ReadAt)
		return age < 0 || age >= keptThreadLife
	})
	return file.Threads
}

// save keeps what was read. Of two commands at one time, the last one writes the
// file, whole; what it does not hold of the other is read again. A file that
// cannot be written keeps nothing, and is no fault of the command.
func (t *threadCounts) save() {
	maps.DeleteFunc(t.read, func(_ string, kept keptThread) bool { return t.newest.Sub(kept.Row.activity()) < settledAfter })
	if t.home == "" || len(t.read) == 0 {
		return
	}
	file := t.kept
	if file.Threads = t.load(); file.Threads == nil {
		file.Threads = map[string]keptThread{}
	}
	maps.Copy(file.Threads, t.read)
	if data, err := json.Marshal(file); err == nil {
		_ = standinghome.WriteBeside(t.home, keptThreadsFile, data)
	}
}

// count is each thread of page with its count, in the page's order. A thread
// whose row is as it was when it was read is not read again. When ctx ends, what
// was read by then is kept.
func (t *threadCounts) count(ctx context.Context, page *awid.ConversationsResponse) (mailThreadsAnswer, error) {
	items := make([]mailThreadItem, len(page.Conversations))
	changed := &awid.ConversationsResponse{QuietLinesExcluded: page.QuietLinesExcluded}
	var places []int
	for i, row := range page.Conversations {
		kept, found := t.kept.Threads[row.ConversationID]
		if !found || kept.Row != markOf(row) {
			changed.Conversations, places = append(changed.Conversations, row), append(places, i)
			continue
		}
		t.parents[row.ConversationID] = kept.Parent
		items[i] = mailThreadItem{ConversationItem: row, counted: kept.counted(row.ConversationID, row.Title), withPerson: kept.WithPerson,
			Thread: threadState{ParentConversationID: kept.Parent, Resolved: kept.Resolved}}
	}
	read, err := readEachThread(ctx, t.c, changed, t.parents)
	for i, item := range read.Conversations {
		// The row as the service gave it: a read changes its last mail.
		item.ConversationItem = changed.Conversations[i]
		if !item.Thread.unread {
			item.counted = countedThreadOf(item.ConversationID, item.Title, item.mail, item.Thread, t.person, t.c.identity(), t.now)
			item.withPerson = personInThread(item.mail, t.person)
		}
		if kept, ok := keepThread(item, t.now); ok {
			t.read[item.ConversationID] = kept
		}
		items[places[i]] = item
	}
	if err != nil {
		return mailThreadsAnswer{}, err
	}
	return mailThreadsAnswer{Conversations: items, NextCursor: page.NextCursor}, nil
}

// noted is list, and notes the newest activity of each page: the service's own
// time is not before it.
func (t *threadCounts) noted(list func(cursor string) (*awid.ConversationsResponse, error)) func(cursor string) (*awid.ConversationsResponse, error) {
	return func(cursor string) (*awid.ConversationsResponse, error) {
		page, err := list(cursor)
		if err != nil {
			return nil, err
		}
		for _, row := range page.Conversations {
			if at := markOf(row).activity(); at.After(t.newest) {
				t.newest = at
			}
		}
		return page, nil
	}
}

// loops reports whether the thread child, right under root, is above it too:
// then it counts as a top thread (walkThreadParents). No other loop has a thread
// under root in it, since a thread has one parent.
func (t *threadCounts) loops(ctx context.Context, child, root string) bool {
	loop, _ := walkThreadParents(ctx, t.c, child, root, t.parents, parentByRow)
	return loop
}

// withoutPerson reports whether the row alone says that the person is not in the
// thread: it is between the reader and one other, and that one and the person
// both have a stable ID, which are not the same.
func withoutPerson(row awid.ConversationItem, person, self string) bool {
	const stable = "did:aw:"
	pair := nativeThreadPair(&row, row.ConversationID, self)
	other := pair[0]
	if other == self {
		other = pair[1]
	}
	return strings.HasPrefix(person, stable) && strings.HasPrefix(other, stable) && other != person && self != person
}
