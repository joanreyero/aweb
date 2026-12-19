package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	aweb "github.com/awebai/aw/aweb"
	"github.com/awebai/aw/aweb/awid"
)

// fakeMailService is the part of the service that `mail threads` reads, over
// a fixed set of threads: the list, the unread inbox, and each thread in
// either order, each in pages, as the service gives them. It counts each kind
// of request.
type fakeMailService struct {
	threads  [][]awid.InboxMessage // each in time order
	reader   string
	mu       sync.Mutex
	requests map[string]int
}

// count notes one request of a kind; requests come in parallel.
func (f *fakeMailService) count(kind string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests[kind]++
}

// take is the requests counted so far, and starts a new count.
func (f *fakeMailService) take() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.requests
	f.requests = map[string]int{}
	return out
}

func (f *fakeMailService) rows() awid.ConversationsResponse {
	var page awid.ConversationsResponse
	for _, thread := range f.threads {
		last := thread[len(thread)-1]
		item := awid.ConversationItem{ConversationID: last.ConversationID, Title: last.ConversationID,
			LastMessageAt: last.CreatedAt, LastMessageFrom: last.FromAlias, LastMessagePreview: last.Body}
		if last.Encrypted != nil {
			item.LastMessagePreview = ""
		}
		for _, msg := range thread {
			if msg.ToStableID == f.reader && msg.ReadAt == nil {
				item.UnreadCount++
			}
		}
		page.Conversations = append(page.Conversations, item)
	}
	return page
}

// paged answers one page of messages from offset cursor.
func paged(w http.ResponseWriter, messages []awid.InboxMessage, limit int, cursor string) {
	from, _ := strconv.Atoi(cursor)
	to := min(from+limit, len(messages))
	out := awid.InboxResponse{Messages: messages[from:to], HasMore: to < len(messages)}
	if out.HasMore {
		out.NextCursor = strconv.Itoa(to)
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakeMailService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	switch {
	case r.URL.Path == "/v1/conversations":
		f.count("list")
		_ = json.NewEncoder(w).Encode(f.rows())
	case r.URL.Path == "/v1/messages/inbox":
		f.count("inbox")
		var unread []awid.InboxMessage
		for _, thread := range f.threads {
			for _, msg := range thread {
				if msg.ToStableID == f.reader && msg.ReadAt == nil {
					unread = append(unread, msg)
				}
			}
		}
		sort.SliceStable(unread, func(i, j int) bool { return unread[i].CreatedAt > unread[j].CreatedAt })
		paged(w, unread, limit, q.Get("cursor"))
	case strings.HasPrefix(r.URL.Path, "/v1/messages/conversations/"):
		id := strings.TrimPrefix(r.URL.Path, "/v1/messages/conversations/")
		for _, thread := range f.threads {
			if thread[0].ConversationID != id {
				continue
			}
			messages := append([]awid.InboxMessage{}, thread...)
			if q.Get("order") == "desc" {
				f.count("newest mails")
				for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
					messages[i], messages[j] = messages[j], messages[i]
				}
			} else {
				f.count("whole read")
			}
			paged(w, messages, limit, q.Get("cursor"))
			return
		}
		http.NotFound(w, r)
	default:
		f.count("other " + r.URL.Path)
		http.NotFound(w, r)
	}
}

// The walk gives each row exactly the unread count and the last line that
// the whole reads give, on the same threads, and makes far fewer requests:
// one walk of the unread inbox, the newest mails of each thread whose last
// line looks like a line, and a whole read only of what the walk cannot
// settle (Task task-hermione-86).
func TestThreadSummariesWalkMatchesWholeReads(t *testing.T) {
	const person, agent = "did:aw:person", "did:aw:agent"
	read := "2026-12-19T09:00:00Z"
	clock := 0
	mail := func(conversation, from, body string, unread bool) awid.InboxMessage {
		clock++
		msg := awid.InboxMessage{MessageID: fmt.Sprintf("m%05d", clock), ConversationID: conversation,
			Body: body, CreatedAt: fmt.Sprintf("2026-12-19T10:%02d:%02dZ", clock/60, clock%60), VerificationStatus: awid.Verified}
		if from == person {
			msg.FromStableID, msg.FromAlias, msg.ToStableID = person, "joan", agent
		} else {
			msg.FromStableID, msg.FromAlias, msg.ToStableID = agent, "helper", person
		}
		if !unread {
			msg.ReadAt = &read
		}
		return msg
	}
	f := &fakeMailService{reader: person, requests: map[string]int{}}
	kinds := map[string]int{}
	for i := 0; i < 120; i++ {
		id := fmt.Sprintf("%08x-2222-4333-8444-555555555555", i+1)
		var thread []awid.InboxMessage
		kind := []string{"opened with a parent", "last is a parent line", "the person's parent: words", "read, plain", "every mail a line", "encrypted", "encrypted first", "many unread"}[i%8]
		kinds[kind]++
		switch kind {
		case "opened with a parent":
			thread = append(thread, mail(id, agent, "parent: "+testParentUUID1, true), mail(id, agent, "Work starts.", true), mail(id, agent, "Step one.", true))
		case "last is a parent line":
			thread = append(thread, mail(id, agent, "Hello.", true), mail(id, person, "Hi.", false), mail(id, agent, "parent: "+testParentUUID2, true))
		case "the person's parent: words":
			thread = append(thread, mail(id, agent, "Hello.", false), mail(id, person, "parent: is what I mean", false))
		case "read, plain":
			thread = append(thread, mail(id, agent, "Hello.", false), mail(id, person, "Hi.", false))
		case "every mail a line":
			thread = append(thread, mail(id, agent, "parent: "+testParentUUID1, true), mail(id, agent, "parent: none", true))
		case "encrypted":
			secret := mail(id, agent, "", true)
			secret.ContentMode, secret.Encrypted = awid.ContentModeEncryptedV2, &awid.E2EEMessageEnvelope{}
			thread = append(thread, mail(id, agent, "Hello.", true), secret)
		case "encrypted first":
			// A row of the walk that it cannot read: with the reader's keys it
			// could be a line, so the thread is read whole.
			secret := mail(id, agent, "", true)
			secret.ContentMode, secret.Encrypted = awid.ContentModeEncryptedV2, &awid.E2EEMessageEnvelope{}
			thread = append(thread, secret, mail(id, agent, "Hello.", true))
		case "many unread":
			for j := 0; j < 12; j++ {
				body := fmt.Sprintf("Step %d.", j)
				if j%4 == 0 {
					body = "parent: " + testParentUUID1
				}
				thread = append(thread, mail(id, agent, body, true))
			}
		}
		f.threads = append(f.threads, thread)
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	raw, err := awid.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := messaging{Client: &aweb.Client{Client: raw}, personCache: &personIDCache{done: true, id: person}}
	c.Client.SetStableID(person)
	ctx := context.Background()

	whole, walked := f.rows(), f.rows()
	adjustByWholeReads(ctx, c, rowsToAdjust(&whole))
	wholeRequests := f.take()
	adjustVisibleThreadSummaries(ctx, c, &walked)
	walkRequests := f.take()

	for i := range whole.Conversations {
		if !reflect.DeepEqual(whole.Conversations[i], walked.Conversations[i]) {
			t.Errorf("thread %d (%s):\nwhole reads %+v\nthe walk    %+v", i, f.threads[i][0].Body, whole.Conversations[i], walked.Conversations[i])
		}
	}
	// What the whole reads change, so that the comparison is not empty.
	before := f.rows()
	changed := 0
	for i := range before.Conversations {
		if !reflect.DeepEqual(before.Conversations[i], whole.Conversations[i]) {
			changed++
		}
	}
	if changed < 50 {
		t.Fatalf("the whole reads change %d rows; the data should make them change many", changed)
	}
	if wholeRequests["whole read"] != 120-kinds["read, plain"] || len(wholeRequests) != 1 {
		t.Fatalf("the whole reads made %v; want one whole read of each row that may hold a line", wholeRequests)
	}
	unread := 0
	for _, row := range f.rows().Conversations {
		unread += row.UnreadCount
	}
	want := map[string]int{
		"inbox":        (unread + 199) / 200, // pages of 200
		"newest mails": kinds["last is a parent line"] + kinds["the person's parent: words"] + kinds["every mail a line"],
		"whole read":   kinds["encrypted"] + kinds["encrypted first"],
	}
	if !reflect.DeepEqual(walkRequests, want) {
		t.Fatalf("the walk made %v; want %v", walkRequests, want)
	}
}

// On the real service, from both sides: plain `mail threads` (the walk) gives
// each thread the unread count and the last line that `mail threads --state`
// gives, which reads each thread whole.
func TestThreadListWalkMatchesWholeReadsOnTheService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	w, agent, person, _ := personAndHelper(t, ctx)
	to := w.person.Person.StableID
	open := func(subject string, parent ...string) threadRun {
		args := []string{"send", "--to-did", to, "--subject", subject, "--body", subject + " starts."}
		if len(parent) > 0 {
			args = append(args, "--parent", parent[0])
		}
		return agent(args...).thread(t)
	}
	top := open("Top")
	// Read by the person before the rest: its mail is read.
	_ = person("inbox")
	child := open("Child", top.ConversationID)
	agent("send", "--conversation-id", child.ConversationID, "--body", "Step one.").thread(t)
	moved := open("Moved")
	agent("send", "--conversation-id", moved.ConversationID, "--parent", top.ConversationID).thread(t)
	replied := open("Replied")
	person("reply", replied.MessageID, "--body", "parent: is what I mean").thread(t)
	cleared := open("Cleared", top.ConversationID)
	person("reply", cleared.MessageID, "--body", "Thanks.").thread(t)
	agent("send", "--conversation-id", cleared.ConversationID, "--parent", "none").thread(t)
	plain := open("Plain")
	for i := 0; i < 5; i++ {
		agent("send", "--conversation-id", plain.ConversationID, "--body", fmt.Sprintf("Step %d.", i)).thread(t)
	}

	for who, run := range map[string]func(...string) commandRun{"agent": agent, "person": person} {
		var walked awid.ConversationsResponse
		if r := run("threads", "--limit", "100"); r.exit != 0 || json.Unmarshal(r.stdout, &walked) != nil {
			t.Fatalf("the %s's threads: exit %d: %s %s", who, r.exit, r.stdout, r.stderr)
		}
		var whole mailThreadsAnswer
		if r := run("threads", "--limit", "100", "--state"); r.exit != 0 || json.Unmarshal(r.stdout, &whole) != nil {
			t.Fatalf("the %s's threads --state: exit %d: %s %s", who, r.exit, r.stdout, r.stderr)
		}
		if len(walked.Conversations) != len(whole.Conversations) || len(walked.Conversations) < 6 {
			t.Fatalf("the %s lists %d threads, and %d with --state; want the same 6 or more", who, len(walked.Conversations), len(whole.Conversations))
		}
		for i, got := range walked.Conversations {
			if want := whole.Conversations[i].ConversationItem; !reflect.DeepEqual(got, want) {
				t.Errorf("the %s's thread %s:\nthe walk     %+v\nwhole reads  %+v", who, got.Title, got, want)
			}
		}
	}
}
