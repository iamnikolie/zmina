// Package doctor is the checks of zmina doctor that need nothing of the command layer: each reads a crew (or what it
// holds) and reports its lines through add(name, level, format, args...). The command, the checks that need the app,
// and the ones whose helpers other commands share stay in cmd.
package doctor
