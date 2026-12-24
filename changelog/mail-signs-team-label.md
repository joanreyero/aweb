- A team member with no address of its own signs its team label,
  `<team domain>/<alias>`, in `from` when `aweb mail` sends a plaintext mail to an
  address in another namespace, or replies in a conversation with one. Its own
  service refused such a mail to another server before
  (`Federation signed_payload from does not match`). A mail inside the team's
  namespace signs what it signed before.
