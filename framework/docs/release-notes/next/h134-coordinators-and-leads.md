## Changed

- **`aweb.threads` says how coordinators and leads share what they know.** A
  coordinator reads the coordinators' channel before it acts, posts there in
  the same turn what the others need, and answers a lead's question in the turn
  in which it comes. Before the person is asked, a lead asks its coordinator,
  and a coordinator the other coordinators; after 10 minutes with no answer,
  the one that has the question asks the person. What only the person can give,
  such as a sign-off or a look at a screen, goes straight to them. The warm
  agent no longer reads the channel each hour: new lines reach it by
  themselves. In `aweb.threads-starter-roles` the maintainer is that
  coordinator, and the product expert a lead.
