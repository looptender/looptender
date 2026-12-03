package main

import "github.com/looptender/looptender/internal/displayname"

const dockNoteHidden = displayname.Hidden

func dockMaskNote(note string) (string, bool) { return displayname.MaskIdentifiers(note) }
