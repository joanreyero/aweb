## Changed

- **The stream form's rule for the answer after the last tool call no longer
  asks for "the whole answer".** The reply holds every text of the turn, so
  an agent that wrote a part of its answer before a tool call and then the
  whole answer after it sent that part two times. The line now says to end
  with the answer, and that what came before the last tool call is already
  in the reply and is not written again
  ([aweb.messaging](../aweb-messaging.md#the-stream-form)). An agent that
  runs gets it with a refresh.
