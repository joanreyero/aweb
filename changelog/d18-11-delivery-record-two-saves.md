- The channel and the wake: when two saves of the record of delivered and
  waiting messages overlap, an entry made meanwhile is no longer lost. Before,
  a message could be missing from the record after its save had returned, and
  could be shown again after a restart, or not be tried again by itself.
