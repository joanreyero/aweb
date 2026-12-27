## Fixed

- **The stream bridge goes on when a program of its own cannot be started.** An
  error of the start itself (`ETXTBSY`, `ENOMEM`) counts now as any other end of
  that program: the mail stream starts again after its wait, the turn goes on
  without drafts until a later one starts them, and the look at Claude's help is
  left out. The terminal says each
  ([aweb-messaging.md](../aweb-messaging.md#the-stream-form)).
