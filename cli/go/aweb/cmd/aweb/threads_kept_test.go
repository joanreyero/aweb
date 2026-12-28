package main

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	aweb "github.com/awebai/aw/aweb"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// keptWorld is an agent whose own mails to its person are signed, on a service
// that counts the reads of each thread. began is when its first thread began.
type keptWorld struct {
	threadService
	key           ed25519.PrivateKey
	agent, person string
	began         time.Time
	client        *awid.Client
}

func newKeptWorld(t *testing.T) *keptWorld {
	t.Helper()
	w := &keptWorld{key: ed25519.NewKeyFromSeed(make([]byte, 32)), person: "did:aw:person", began: time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)}
	w.mails = map[string][]awid.InboxMessage{}
	w.agent = awid.ComputeDIDKey(w.key.Public().(ed25519.PublicKey))
	client, err := awid.NewWithIdentity(eventsProxyServing(t, w.ServeHTTP), w.key, w.agent)
	if err != nil {
		t.Fatal(err)
	}
	client.SetResolver(&recordingResolver{})
	w.client = client
	return w
}

func threadID(n int) string { return fmt.Sprintf("%08d-2222-4333-8444-555555555555", n) }

func (w *keptWorld) at(minute int) string {
	return w.began.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339)
}

// say adds a mail of the agent to the thread n, and moves its row. The row of a
// new thread names to as the other party.
func (w *keptWorld) say(t *testing.T, n, minute int, to, body string) {
	t.Helper()
	id := threadID(n)
	env := &awid.MessageEnvelope{FromDID: w.agent, ToDID: to, ToStableID: to, Type: "mail", Subject: fmt.Sprintf("Title %d", n), Body: body,
		Timestamp: w.at(minute), MessageID: fmt.Sprintf("%08d-%04d-4333-8444-666666666666", n, minute), ConversationID: id}
	signature, err := awid.SignMessage(w.key, env)
	if err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.mails[id] = append(w.mails[id], awid.InboxMessage{MessageID: env.MessageID, ConversationID: id, FromDID: w.agent, ToDID: to, ToStableID: to, Subject: env.Subject, Body: body,
		CreatedAt: env.Timestamp, Signature: signature, SigningKeyID: w.agent, SignedPayload: awid.CanonicalJSON(env),
		SenderMembership: &awid.SenderMembership{TeamID: "crew:acme.com", State: "active", MemberDIDKey: w.agent, MemberAlias: "sam"}})
	for i := range w.listed {
		if w.listed[i].ConversationID == id {
			w.listed[i].LastMessageAt = env.Timestamp
			return
		}
	}
	row := indexRow(id, threadIdentity{did: w.agent}, threadIdentity{stableID: to})
	row.Title, row.FirstMessageID, row.LastMessageAt = env.Subject, env.MessageID, env.Timestamp
	w.listed = append(w.listed, row)
}

// messaging is the agent's client in the seat of home, for one command.
func (w *keptWorld) messaging(home standinghome.Home) messaging {
	agent, valid := string(awid.IDCertificateKindAgent), true
	return messaging{Client: &aweb.Client{Client: w.client}, Home: home, personCache: &personIDCache{done: true, id: w.person},
		parentStatus: &parentStatus{self: &parentSelf{who: whoAnswer{ID: w.agent, IDChainResult: awid.IDChainResult{Kind: &agent, IdentityValid: &valid, HumanID: &w.person}}, since: time.Now()}}}
}

// card is the card of the thread n, and the threads that it read, each with how
// many times.
func (w *keptWorld) card(t *testing.T, home standinghome.Home, n int) (threadCard, map[int]int) {
	t.Helper()
	w.mu.Lock()
	w.whole = nil
	w.mu.Unlock()
	card, _, err := readThreadCard(t.Context(), w.messaging(home), threadID(n))
	if err != nil {
		t.Fatal(err)
	}
	return card, w.reads(t)
}

func (w *keptWorld) reads(t *testing.T) map[int]int {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	reads := map[int]int{}
	for id, times := range w.whole {
		var n int
		if _, err := fmt.Sscanf(id, "%08d-", &n); err != nil {
			t.Fatalf("a read of %s", id)
		}
		reads[n] = times
	}
	return reads
}

// The threads of the test: 1 is the oldest, 2 and 3 are under it, 4 is under 2,
// 5 is beside them, 6 is with another agent, and 7 is an hour newer than all.
func (w *keptWorld) seven(t *testing.T) {
	t.Helper()
	const points = "points: One to go\n<items boxes>\n  <item>The list</item>\n</items>"
	w.say(t, 1, 0, w.person, "I start.")
	w.say(t, 2, 1, w.person, "parent: "+threadID(1))
	w.say(t, 3, 2, w.person, "parent: "+threadID(1))
	w.say(t, 4, 3, w.person, "parent: "+threadID(2))
	w.say(t, 4, 4, w.person, points)
	w.say(t, 5, 5, w.person, "Another matter.")
	w.say(t, 6, 6, "did:aw:other", "parent: "+threadID(1))
	w.say(t, 7, 70, w.person, "News.")
}

// A card reads a thread whole one time, and again only when its row changed. It
// never reads a thread that the person is not in. What it says is what a card
// says that has nothing kept.
func TestACardReadsAnUnchangedThreadOneTime(t *testing.T) {
	w := newKeptWorld(t)
	w.seven(t)
	o := newCoordinatorsOrg(t, "")
	o.answer(t, "rows", []any{})
	seat := func() standinghome.Home {
		record := leadRecord()
		record["workspace"] = map[string]any{"deployment": o.folder}
		return agentSeat(t, record)
	}
	home := seat()
	same := func(when string, wantReads map[int]int) threadCard {
		t.Helper()
		card, reads := w.card(t, home, 1)
		if !maps.Equal(reads, wantReads) {
			t.Errorf("%s: the whole reads %v; want %v", when, reads, wantReads)
		}
		fresh, _ := w.card(t, seat(), 1)
		if !reflect.DeepEqual(card, fresh) {
			t.Errorf("%s: the card\n%+v\nand with nothing kept\n%+v", when, card, fresh)
		}
		return card
	}
	first := same("the first card", map[int]int{1: 1, 2: 1, 3: 1, 4: 1, 5: 1, 7: 1})
	if len(first.Threads) != 2 || first.Threads[0].ConversationID != threadID(2) || !*first.Threads[0].Open || *first.Threads[1].Open {
		t.Fatalf("the threads under it: %+v; want 2, open by the point in 4, and 3, closed", first.Threads)
	}
	// 7 has the newest activity: a mail stored a moment before it may still come.
	same("again", map[int]int{1: 1, 7: 1})

	w.say(t, 4, 71, w.person, "points: Done\n<items boxes>\n  <item done>The list</item>\n</items>")
	if card := same("a new mail in 4", map[int]int{1: 1, 4: 1, 7: 1}); *card.Threads[0].Open {
		t.Errorf("the threads after the point is done: %+v; want 2 closed", card.Threads)
	}
	// A quiet line does not move the thread's last mail.
	w.say(t, 5, 80, w.person, "parent: "+threadID(3))
	w.say(t, 7, 90, w.person, "More news.")
	w.mu.Lock()
	for i := range w.listed {
		if row := &w.listed[i]; row.ConversationID == threadID(5) {
			row.LastMessageAt, row.ThreadLines = w.at(5), &[]awid.InboxMessage{w.mails[threadID(5)][1]}
		}
	}
	w.mu.Unlock()
	same("a quiet line in 5", map[int]int{1: 1, 4: 1, 5: 1, 7: 1})
	same("again after the line", map[int]int{1: 1, 7: 1})

	// What is kept holds for one build, one agent and one person, for a day.
	path := standinghome.BesidePath(home.Root, keptThreadsFile)
	for _, change := range []func(*keptThreads){
		func(f *keptThreads) { f.Client = "aweb of before" },
		func(f *keptThreads) { f.Agent = "did:aw:other" },
		func(f *keptThreads) { f.Person = "did:aw:other" },
		func(f *keptThreads) {
			for id, kept := range f.Threads {
				kept.ReadAt = kept.ReadAt.Add(-keptThreadLife)
				f.Threads[id] = kept
			}
		},
	} {
		var file keptThreads
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &file) != nil || len(file.Threads) != 4 {
			t.Fatalf("what is kept: %v, %s", err, data)
		}
		change(&file)
		if data, err = json.Marshal(file); err != nil || os.WriteFile(path, data, 0o600) != nil {
			t.Fatal(err)
		}
		same("what another counted", map[int]int{1: 1, 2: 1, 3: 1, 4: 1, 5: 1, 7: 1})
	}
	if err := os.WriteFile(path, []byte("no JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	same("a file that is broken", map[int]int{1: 1, 2: 1, 3: 1, 4: 1, 5: 1, 7: 1})
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v, %v; want it private", info, err)
	}
}

// A resolve finds the threads under its thread by the same counts, and also one
// that the person is not in. An identity home that is no agent's keeps nothing.
func TestAResolveReadsAnUnchangedThreadOneTime(t *testing.T) {
	w := newKeptWorld(t)
	w.seven(t)
	home := agentSeat(t, leadRecord())
	children := func(home standinghome.Home) (string, map[int]int) {
		t.Helper()
		w.mu.Lock()
		w.whole = nil
		w.mu.Unlock()
		open, err := openChildrenOf(t.Context(), w.messaging(home), threadID(1), "", w.person, w.began)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, child := range open {
			titles = append(titles, child.Title)
		}
		return strings.Join(titles, ", "), w.reads(t)
	}
	all := map[int]int{2: 1, 3: 1, 4: 1, 5: 1, 6: 1, 7: 1}
	plain := standinghome.Home{Root: filepath.Join(t.TempDir(), "home")}
	for _, c := range []struct {
		name string
		home standinghome.Home
		want map[int]int
	}{{"the first time", home, all}, {"again", home, map[int]int{7: 1}}, {"no agent's home", plain, all}, {"no agent's home again", plain, all}} {
		// The parent line of 6 names an agent, not the person: it is no line.
		if titles, reads := children(c.home); titles != "Title 2, Title 3" || !maps.Equal(reads, c.want) {
			t.Errorf("%s: the threads %q, the whole reads %v; want 2 and 3, and %v", c.name, titles, reads, c.want)
		}
	}
	if card, reads := w.card(t, home, 1); len(card.Threads) != 2 || !maps.Equal(reads, map[int]int{1: 1, 7: 1}) {
		t.Errorf("a card after it: %+v, the whole reads %v; want what the resolve kept", card.Threads, reads)
	}
}

// A count is kept only when nothing but a new row can change it, and when all of
// it is kept.
func TestKeepThread(t *testing.T) {
	person, agent, _, binding := stateWorld()
	item := func(change func(*mailThreadItem), more ...awid.InboxMessage) mailThreadItem {
		rows := slices.Concat(resolveRows(person, agent), []awid.InboxMessage{plainMailOf("m9", agent, person, "It is half done.")}, more)
		state := threadStateOf("thread", rows, binding)
		item := mailThreadItem{ConversationItem: awid.ConversationItem{ConversationID: "thread", Title: "The count"}, Thread: state, mail: rows,
			counted: countedThreadOf("thread", "The count", rows, state, person.stableID, agent, time.Now())}
		if change != nil {
			change(&item)
		}
		return item
	}
	for name, c := range map[string]struct {
		item mailThreadItem
		kept bool
	}{
		"points, a Task and a dropped line":  {item(nil, plainMailOf("m2", agent, person, "task: task-1"), plainMailOf("m3", agent, person, "dropped: Not needed.")), true},
		"a message of the person that waits": {item(nil, plainMailOf("m2", person, agent, "And the list?")), false},
		"a state that cannot be told":        {item(func(i *mailThreadItem) { i.counted.unknown = "m1 cannot be checked" }), false},
		"a person who is not known":          {item(func(i *mailThreadItem) { i.counted.messageUnknown = "no person" }), false},
		"a parent line that waits":           {item(func(i *mailThreadItem) { i.Thread.ParentCheck = unavailableParent("m1") }), false},
		"a thread that was not read":         {item(func(i *mailThreadItem) { i.Thread.unread, i.counted = true, nil }), false},
		"a mail that waits for its check":    {item(func(i *mailThreadItem) { i.mail[0].VerificationStatus = awid.VerificationStale }), false},
		"a mail that was not decrypted":      {item(func(i *mailThreadItem) { i.mail[0].DecryptError = "no key" }), false},
	} {
		kept, ok := keepThread(c.item, time.Now())
		if ok != c.kept {
			t.Errorf("%s: kept %t; want %t (%+v)", name, ok, c.kept, c.item.counted)
		}
		if !ok {
			continue
		}
		var read keptThread
		data, err := json.Marshal(kept)
		if err != nil || json.Unmarshal(data, &read) != nil || !reflect.DeepEqual(read.counted("thread", "The count"), c.item.counted) {
			t.Errorf("%s: read again %+v; want %+v (%v)", name, read.counted("thread", "The count"), c.item.counted, err)
		}
	}
}

// Only two stable IDs that differ say that the person is not in a thread.
func TestWithoutPerson(t *testing.T) {
	is := func(id string) threadIdentity { return threadIdentity{stableID: id} }
	three := indexRow("c", is("did:aw:agent"), is("did:aw:other"))
	three.ParticipantDetails = append(three.ParticipantDetails, three.ParticipantDetails[0])
	for name, c := range map[string]struct {
		row    awid.ConversationItem
		person string
		want   bool
	}{
		"with the person":            {indexRow("c", is("did:aw:agent"), is("did:aw:person")), "did:aw:person", false},
		"with another agent":         {indexRow("c", is("did:aw:other"), is("did:aw:agent")), "did:aw:person", true},
		"a party with a key only":    {indexRow("c", is("did:aw:agent"), is("did:key:other")), "did:aw:person", false},
		"a person with a key only":   {indexRow("c", is("did:aw:agent"), is("did:aw:other")), "did:key:person", false},
		"more than two parties":      {three, "did:aw:person", false},
		"a row that names no party":  {awid.ConversationItem{ConversationType: "mail", ConversationID: "c"}, "did:aw:person", false},
		"a row without the reader":   {indexRow("c", is("did:aw:third"), is("did:aw:other")), "did:aw:person", false},
		"the person reads it itself": {indexRow("c", is("did:aw:agent"), is("did:aw:other")), "did:aw:agent", false},
	} {
		if got := withoutPerson(c.row, c.person, "did:aw:agent"); got != c.want {
			t.Errorf("%s: %t; want %t", name, got, c.want)
		}
	}
}

// Commands that keep their counts at one time leave a whole file.
func TestCountsKeptAtOneTime(t *testing.T) {
	w := newKeptWorld(t)
	home := agentSeat(t, leadRecord())
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			counts := newThreadCounts(w.messaging(home), w.person, "root", "")
			counts.read[threadID(i)], counts.newest = keptThread{ReadAt: counts.now, Task: "task-1"}, w.began
			counts.save()
		})
	}
	all.Wait()
	kept := newThreadCounts(w.messaging(home), w.person, "root", "").kept.Threads
	if len(kept) == 0 {
		t.Fatal("nothing was kept")
	}
	for id, thread := range kept {
		if thread.Task != "task-1" {
			t.Errorf("%s: %+v", id, thread)
		}
	}
}
