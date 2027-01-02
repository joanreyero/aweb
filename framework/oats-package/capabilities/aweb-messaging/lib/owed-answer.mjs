// What the client answers about what is owed in an agent's threads with its person, and about the last look
// for a message that came while its address ended, as the release and the retire of a seat give it on.

/** The exit codes of the client's two refusals (`aweb thread owed`, `aweb workspace delete`). */
const REFUSED = Object.freeze({ 10: "owed", 11: "not_known" });
/** How many threads a refusal names; the answer beside it (`owed`) has them all. */
const NAMED = 5;

/** A release that ended nothing, and why: `kind` is "owed", "not_known" or "unsupported". */
export const refused = (kind, message, owed) => ({ refused: { kind, message, ...(owed ? { details: { owed } } : {}) } });

const OWED_SAID = {
  question: () => "a question to the person is open",
  message: () => "a message of the person waits",
  task: (o) => `the Task ${o.name || o.id} is in progress`,
  point: () => "a point is open",
  agent: (o) => `${o.name || o.id} runs for it`,
  thread: () => "a thread under it is open",
};
/** What the client's answer about the agent's threads says, in one line. */
export function owedSaid(owed) {
  const threads = Array.isArray(owed?.threads) ? owed.threads : [], known = owed?.answer === "owed";
  const named = threads.map((t) => ({ t, things: known ? (t.owed ?? []).map((o) => OWED_SAID[o.kind]?.(o) ?? o.kind) : (t.not_known ?? []).map((u) => u.why) })).filter(({ things }) => things.length);
  const said = [...(known ? [] : (owed?.not_known ?? []).map((u) => u.why)),
    ...named.slice(0, NAMED).map(({ t, things }) => `"${t.title || "(untitled)"}" (${t.conversation_id}): ${[...new Set(things)].join(", ")}`),
    ...(named.length > NAMED ? [`and ${named.length - NAMED} more threads`] : [])].join("; ");
  const lead = known ? "something is owed in its threads with the person" : "what is owed in its threads with the person is not known";
  return said ? `${lead}: ${said}` : lead;
}

/** The refusal that the client's `answer` is, or null when it is none. `owed` is the client's answer about
 *  the threads. */
export function refusalOf(answer, owed) {
  const kind = REFUSED[answer.status];
  return kind && owed ? refused(kind, owedSaid(owed), owed) : null;
}

/** The client's exit code of an end that is done, where its last look found a message or was not made. */
export const RETIRED_UNREAD = 12;
/** The client's last look, as the kernel takes it. */
export const lastLookOf = (look) => look?.made === true && Array.isArray(look.messages)
  ? { made: true, messages: look.messages.map((m) => ({ conversationId: m.conversation_id, title: m.title, messageId: m.message_id, createdAt: m.created_at })) }
  : { made: false, why: look?.why ?? "the client said nothing of it", messages: [] };
