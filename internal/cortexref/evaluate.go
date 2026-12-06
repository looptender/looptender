package cortexref

import "sort"

// target is one referable entry: a carried record or a declared omission.
type target struct {
	scope   string
	kind    Kind
	record  int // index into Records, or -1 for an omission
	omitted bool
	pos     int // document position: records first, then omissions
}

// Evaluate decodes raw and derives the reading of every record. It refuses the
// whole document on any violation of the contract.
func Evaluate(raw []byte) (Result, error) {
	doc, err := Decode(raw)
	if err != nil {
		return Result{}, err
	}
	return evaluate(doc)
}

func evaluate(doc Document) (Result, error) {
	byID := map[string]target{}
	for i, r := range doc.Records {
		if _, dup := byID[r.ID]; dup {
			return Result{}, refuseRecord(RefusalDuplicateID, r.ID)
		}
		byID[r.ID] = target{scope: r.Scope, kind: r.Kind, record: i, pos: i}
	}
	for j, o := range doc.Omissions {
		if _, dup := byID[o.ID]; dup {
			return Result{}, refuse(RefusalDuplicateID)
		}
		byID[o.ID] = target{scope: o.Scope, kind: o.Kind, record: -1, omitted: true, pos: len(doc.Records) + j}
	}

	ev := make([]Evaluated, len(doc.Records))
	supersededBy := map[string][]string{}
	revokedBy := map[string][]string{}
	pairs := map[[2]string]bool{}
	relatesToOmitted := make([]bool, len(doc.Records))
	for i, r := range doc.Records {
		ev[i] = Evaluated{Record: r, TrustState: TrustStateUnverified}
		superseded := map[string]bool{}
		for k, refs := range [][]string{r.Supersedes, r.ConflictsWith, r.Revokes} {
			seen := map[string]bool{}
			for _, id := range refs {
				if id == r.ID {
					return Result{}, refuseRecord(RefusalSelfReference, r.ID)
				}
				if seen[id] {
					return Result{}, refuseRecord(RefusalDuplicateReference, r.ID)
				}
				seen[id] = true
				// A record may supersede and conflict with the same target (as
				// in cortexrecords), but replacing and withdrawing it at once
				// is two incompatible readings.
				if k == 0 {
					superseded[id] = true
				} else if k == 2 && superseded[id] {
					return Result{}, refuseRecord(RefusalOverlappingRelation, r.ID)
				}
				t, ok := byID[id]
				if !ok {
					// Every absent target must be declared as an omission.
					return Result{}, refuseRecord(RefusalDanglingReference, r.ID)
				}
				if t.scope != r.Scope {
					return Result{}, refuseRecord(RefusalCrossScope, r.ID)
				}
				if t.omitted {
					relatesToOmitted[i] = true
				}
				switch k {
				case 0:
					supersededBy[id] = append(supersededBy[id], r.ID)
				case 1:
					a, b := r.ID, id
					if order(byID, a) > order(byID, b) {
						a, b = b, a
					}
					pairs[[2]string{a, b}] = true
				case 2:
					if t.kind == KindPersonDecision && (r.Kind != KindPersonDecision || r.Provenance == nil || r.Provenance.Kind != ProvenanceRecordedPersonStatement) {
						return Result{}, refuseRecord(RefusalRevocationOfDecision, r.ID)
					}
					if !t.omitted && len(doc.Records[t.record].Revokes) > 0 {
						return Result{}, refuseRecord(RefusalRevocationChain, r.ID)
					}
					revokedBy[id] = append(revokedBy[id], r.ID)
				}
			}
		}
	}

	// Supersession must be acyclic over carried records.
	marks := make([]int, len(doc.Records))
	var visit func(int) bool
	visit = func(i int) bool {
		switch marks[i] {
		case 1:
			return false
		case 2:
			return true
		}
		marks[i] = 1
		for _, id := range doc.Records[i].Supersedes {
			if t := byID[id]; !t.omitted && !visit(t.record) {
				return false
			}
		}
		marks[i] = 2
		return true
	}
	for i := range doc.Records {
		if !visit(i) {
			return Result{}, refuseRecord(RefusalSupersessionCycle, doc.Records[i].ID)
		}
	}

	// Two lapses of one target (two successors, two revokers, or a successor
	// and a revoker) are accepted only when their sources declare a conflict.
	allIDs := make([]string, 0, len(byID))
	for id := range byID {
		allIDs = append(allIDs, id)
	}
	sort.Slice(allIDs, func(a, b int) bool { return order(byID, allIDs[a]) < order(byID, allIDs[b]) })
	for _, id := range allIDs {
		sources := append(append([]string{}, supersededBy[id]...), revokedBy[id]...)
		for a := 0; a < len(sources); a++ {
			for b := a + 1; b < len(sources); b++ {
				x, y := sources[a], sources[b]
				if order(byID, x) > order(byID, y) {
					x, y = y, x
				}
				if !pairs[[2]string{x, y}] {
					code := RefusalAmbiguousSupersession
					if len(revokedBy[id]) > 0 {
						code = RefusalAmbiguousLapse
					}
					return Result{}, refuseRecord(code, id)
				}
			}
		}
	}

	ordered := make([][2]string, 0, len(pairs))
	for p := range pairs {
		ordered = append(ordered, p)
	}
	sort.Slice(ordered, func(x, y int) bool {
		if a, b := order(byID, ordered[x][0]), order(byID, ordered[y][0]); a != b {
			return a < b
		}
		return order(byID, ordered[x][1]) < order(byID, ordered[y][1])
	})
	res := Result{Document: doc, Conflicts: []ConflictPair{}, Omissions: append([]Omission{}, doc.Omissions...), RuntimeAuthority: RuntimeAuthority}
	peers := map[string][]string{}
	for _, p := range ordered {
		res.Conflicts = append(res.Conflicts, ConflictPair{First: p[0], Second: p[1]})
		peers[p[0]] = append(peers[p[0]], p[1])
		peers[p[1]] = append(peers[p[1]], p[0])
	}

	for i := range ev {
		e := &ev[i]
		e.SupersededBy = supersededBy[e.ID]
		e.RevokedBy = revokedBy[e.ID]
		e.ConflictPeers = peers[e.ID]
		if e.Status == StatusSuperseded && len(e.SupersededBy) == 0 {
			return Result{}, refuseRecord(RefusalSupersededNoSuccessor, e.ID)
		}
		if e.Status == StatusRevoked && len(e.RevokedBy) == 0 {
			return Result{}, refuseRecord(RefusalRevokedNoRevoker, e.ID)
		}
		// Expiry is read against the document's supplied asOf, never a clock.
		e.Expired = e.ValidUntil != nil && !doc.AsOf.Before(*e.ValidUntil)
		e.Standing = derive(e)
		e.ReviewReasons = reasons(e, relatesToOmitted[i])
	}
	res.Records = ev
	return res, nil
}

// order is an entry's document position: records first, then omissions.
func order(byID map[string]target, id string) int { return byID[id].pos }

func derive(e *Evaluated) Standing {
	switch {
	case len(e.RevokedBy) > 0 || e.Status == StatusRevoked:
		return StandingRevoked
	case len(e.SupersededBy) > 0 || e.Status == StatusSuperseded:
		return StandingSuperseded
	case e.Expired:
		return StandingExpired
	case len(e.ConflictPeers) > 0 || e.Status == StatusConflict:
		return StandingConflict
	}
	switch e.Status {
	case StatusResolved:
		return StandingResolved
	case StatusUnknown:
		return StandingUnknown
	case StatusNeedsReview:
		return StandingNeedsReview
	}
	return StandingCurrent
}

func reasons(e *Evaluated, relatesToOmitted bool) []ReviewReason {
	var out []ReviewReason
	add := func(cond bool, r ReviewReason) {
		if cond {
			out = append(out, r)
		}
	}
	open := e.Status == StatusActive || e.Status == StatusUnknown || e.Status == StatusNeedsReview
	settles := e.Kind == KindLaneObligation || e.Kind == KindPersonDecision
	add(len(e.ConflictPeers) > 0 || e.Status == StatusConflict, ReviewUnresolvedConflict)
	add(e.Kind == KindPersonDecision && len(e.SupersededBy) > 0, ReviewSupersededPersonDecision)
	add(e.Kind == KindPersonDecision && len(e.RevokedBy) > 0, ReviewRevokedPersonDecision)
	add(e.Expired && settles && open && len(e.SupersededBy) == 0 && len(e.RevokedBy) == 0, ReviewExpiredUnsettled)
	add(member(FacetValidUntil, e.Incomplete), ReviewExpiryUnknown)
	add(len(e.Incomplete) > 0, ReviewIncompleteRecord)
	add(e.Status == StatusResolved, ReviewUnverifiedCompletion)
	add(e.Status == StatusNeedsReview, ReviewExplicitNeedsReview)
	if v := e.Verification; v != nil {
		add(v.Kind == "supervisor_idle" || v.Kind == "supervisor_completed" || v.Kind == "lane_completed", ReviewNotCorrectnessEvidence)
	}
	add(relatesToOmitted, ReviewRelatesToOmitted)
	return out
}
