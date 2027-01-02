package ask

import (
	"slices"
	"strconv"
	"unicode"
)

const UnnamedTarget = " Nothing was prepared, because your messages do not name what to change. Say the name of the loop, the account or the schedule yourself, and Ask can prepare it."

var genericTargetWords = []string{
	"the", "and", "all", "any", "for", "from", "with", "loop", "loops", "lane", "lanes", "account", "accounts",
	"schedule", "schedules", "route", "routes", "pause", "stop", "resume", "please", "coordinator", "coordinators",
	"project", "thread", "agent", "work", "that", "this", "one", "every", "each", "everything",
}

const identifierRunes = 6

func tellsApart(run []string) bool {
	runes, digits := 0, false
	for _, w := range run {
		letters := []rune(w)
		if len(letters) >= 3 && !slices.Contains(genericTargetWords, w) {
			return true
		}
		if !slices.Contains(genericTargetWords, w) {
			runes += len(letters)
			digits = digits || unicode.IsDigit(letters[0])
		}
	}
	return digits && runes >= identifierRunes
}

func (c Catalog) Saying(questions ...string) Catalog {
	c.Typed = nil
	for _, q := range questions {
		if words := SetupWords(q); len(words) > 0 {
			c.Typed = append(c.Typed, words)
		}
	}
	return c
}

func (c Catalog) typed(run []string) bool {
	for _, all := range c.Typed {
		if SetupHasWords(all, run) {
			return true
		}
	}
	return false
}

func (c Catalog) typedWhole(thing []string) [][]string {
	var out [][]string
	for _, alias := range thing {
		if words := SetupWords(alias); tellsApart(words) && c.typed(words) {
			out = append(out, words)
		}
	}
	return out
}

func (c Catalog) names(target []string, everything [][]string) bool {
	if c.anyName {
		return true
	}
	var typedNames [][]string
	for _, thing := range everything {
		typedNames = append(typedNames, c.typedWhole(thing)...)
	}
	longest := func(words []string) bool {
		return !slices.ContainsFunc(typedNames, func(other []string) bool {
			return len(other) > len(words) && SetupHasWords(other, words)
		})
	}
	if len(typedNames) > 0 {
		return slices.ContainsFunc(c.typedWhole(target), func(words []string) bool {
			carry := 0
			for _, other := range typedNames {
				if slices.Equal(other, words) {
					carry++
				}
			}
			return carry == 1 && longest(words)
		})
	}
	for _, alias := range target {
		words := SetupWords(alias)
		for n := len(words); n >= 1; n-- {
			for i := 0; i+n <= len(words); i++ {
				run := words[i : i+n]
				if !tellsApart(run) || !c.typed(run) {
					continue
				}
				carry := 0
				for _, thing := range everything {
					if slices.ContainsFunc(thing, func(a string) bool { return SetupHasWords(SetupWords(a), run) }) {
						carry++
					}
				}
				if carry == 1 {
					return true
				}
			}
		}
	}
	return false
}

func (c Catalog) namesLoop(key string) bool {
	loop, ok := c.Loops[key]
	if !ok {
		return false
	}
	everything := make([][]string, 0, len(c.Loops))
	for _, l := range c.Loops {
		everything = append(everything, []string{l.Name, l.Key})
	}
	return c.names([]string{loop.Name, loop.Key}, everything)
}

var everyLoopWords = []string{"all", "every", "everything", "each"}

func (c Catalog) namesLoops(keys map[string]bool) bool {
	each := true
	for key := range keys {
		each = each && c.namesLoop(key)
	}
	if each {
		return true
	}
	if !slices.ContainsFunc(everyLoopWords, func(w string) bool { return c.typed([]string{w}) }) {
		return false
	}
	for key, loop := range c.Loops {
		if !loop.Archived && slices.Contains(loop.Can, "pause") && !keys[key] {
			return false
		}
	}
	return true
}

func (c Catalog) stepNamed(loop, said string) (CatalogStep, bool) {
	words := SetupWords(said)
	steps := c.Steps[loop]
	if len(words) == 0 || len(words) > setupMostNames {
		return CatalogStep{}, false
	}
	everything := make([][]string, 0, len(steps))
	for _, s := range steps {
		everything = append(everything, s.Names)
	}
	var found []CatalogStep
	for _, s := range steps {
		meant := slices.ContainsFunc(s.Names, func(alias string) bool { return SetupHasWords(SetupWords(alias), words) })
		if meant && c.names(s.Names, everything) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return CatalogStep{}, false
	}
	return found[0], true
}

func (c Catalog) namesAccount(id string) bool {
	acct, ok := c.Accounts[id]
	if !ok {
		return false
	}
	everything := make([][]string, 0, len(c.Accounts))
	for _, a := range c.Accounts {
		everything = append(everything, []string{a.Label, a.ID})
	}
	return c.names([]string{acct.Label, acct.ID}, everything)
}

func (c Catalog) namesSchedule(id string) bool {
	var target []string
	everything := make([][]string, 0, len(c.Schedules))
	for _, s := range c.Schedules {
		everything = append(everything, []string{s.Name, s.ID})
		if s.ID == id {
			target = []string{s.Name, s.ID}
		}
	}
	return target != nil && c.names(target, everything)
}

func (c Catalog) typedNumber(n int64) bool {
	return c.anyName || c.typed([]string{strconv.FormatInt(n, 10)})
}

func unnamedOnly(raw []byte, c Catalog) bool {
	c.anyName = true
	return ValidateProposal(raw, c) != nil
}
