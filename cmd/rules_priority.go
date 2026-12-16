package cmd

import ()

// The priority rule's facts (which crew's held seat start goes first once memory is enough), gathered by zmina for the beat: this
// crew's rank: and the other crews of this machine that hold a start, each read from its own files as any command here reads them
// (its crew file, its state.json without its lock, its tasks). Only crews under ~/.zmina of this user are read: a crew another user
// runs on the machine is none this zmina can read, and is not ranked against.
