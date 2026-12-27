## Changed

- **`aweb.threads` says how coordinators and leads share what they know.** A
  coordinator reads the coordinators' channel before it acts, posts there in
  the same turn what the others need, and answers a lead's question before its
  other work. A lead asks its coordinator before it asks the person, and asks
  the person itself after 10 minutes with no answer; the sign-off of a plan
  and a look at a screen go straight to the person. The warm agent no longer
  reads the channel each hour: new lines reach it by themselves. In
  `aweb.threads-starter-roles` the maintainer is that coordinator, and the
  product expert a lead.
