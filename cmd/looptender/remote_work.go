package main

import (
	"bytes"
	"errors"
	"net/http"

	"github.com/looptender/looptender/internal/remote"
)

func remoteWorkPolicyAction(action string) string {
	return "work-" + action
}

func (s *remoteServer) getWork(w http.ResponseWriter, r *http.Request, sess *remote.Session, rest string) {
	if s.studio == nil || s.studio.work == nil {
		http.NotFound(w, r)
		return
	}
	_, _, leaf, ok := parseStudioWorkLaneRoute(rest)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if leaf == "events/stream" {
		if !s.svc.OpenStream(sess.ID) {
			http.Error(w, "too many open streams", http.StatusTooManyRequests)
			return
		}
		defer s.svc.CloseStream(sess.ID)
	}
	if !s.studio.serveWork(w, r, nil, "", rest, true) {
		http.NotFound(w, r)
	}
}

func (s *remoteServer) postWork(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, rest, device string) {
	if s.studio == nil || s.studio.work == nil {
		remoteRefuse(w, http.StatusNotFound, "refused")
		return
	}
	loopKey, laneID, leaf, ok := parseStudioWorkLaneRoute(rest)
	if !ok {
		remoteRefuse(w, http.StatusNotFound, "refused")
		return
	}
	switch leaf {
	case "prepare":
		s.prepareWork(w, r, peer, sess, loopKey, laneID, device)
	case "confirm":
		s.confirmWork(w, r, peer, sess, loopKey, laneID, device)
	case "checkpoint/prepare":
		s.prepareWorkCheckpoint(w, r, peer, sess, loopKey, laneID, device)
	case "checkpoint/confirm":
		s.confirmWorkCheckpoint(w, r, peer, sess, loopKey, laneID, device)
	default:
		remoteRefuse(w, http.StatusNotFound, "refused")
	}
}

func (s *remoteServer) prepareWork(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, loopKey, laneID, device string) {
	var req studioWorkPrepareRequest
	if readRemoteBody(r, &req) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	policyAction := remoteWorkPolicyAction(req.Action)
	need := remote.NeedFor(policyAction)
	if !studioWorkActionValid(req.Action) || (need != remote.NeedSession && need != remote.NeedPasskey) {
		s.svc.Record(remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "This action is not available from a remote device. Nothing was changed.")
		return
	}
	prep, err := s.studio.work.prepareAction(loopKey, laneID, req)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errStudioNoLane) {
			code = http.StatusNotFound
		}
		s.svc.Record(remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login, Outcome: "refused", Reason: cutRunes(err.Error(), 120)})
		remoteRefuse(w, code, err.Error())
		return
	}
	token, err := panelRandom(32)
	if err != nil {
		remoteRefuse(w, http.StatusInternalServerError, "A review could not be prepared. Nothing was changed.")
		return
	}
	form := studioWorkForm{
		session:   sess.ID,
		loop:      loopKey,
		lane:      laneID,
		action:    prep.action,
		requestID: prep.requestID,
		optionID:  prep.optionID,
		text:      prep.text,
		digest:    prep.digest,
		expires:   prep.expires,
	}
	reply := studioWorkActionReply{Form: token}
	target := loopKey + "/" + laneID
	if need == remote.NeedPasskey {
		cid, opts, err := s.svc.ConfirmBegin(sess.ID, peer, prep.digest, target, policyAction)
		if err != nil {
			remoteRefuse(w, http.StatusForbidden, err.Error())
			return
		}
		form.challenge = cid
		reply.Passkey = true
		reply.Challenge = cid
		reply.Options = opts
		if exp := s.now().UTC().Add(remote.ChallengeTTL); exp.Before(form.expires) {
			form.expires = exp
		}
	}
	s.workForms.keep(token, form, s.now().UTC())
	reply.Preview = &studioWorkPreview{
		Action:    prep.action,
		Loop:      loopKey,
		Lane:      laneID,
		RequestID: prep.requestID,
		OptionID:  prep.optionID,
		Risk:      prep.risk,
		Elevated:  prep.elevated,
		Summary:   prep.summary,
		Digest:    prep.digest,
		Form:      token,
		ExpiresAt: form.expires,
	}
	remoteJSON(w, http.StatusOK, reply)
}

func (s *remoteServer) confirmWork(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, loopKey, laneID, device string) {
	var req studioWorkConfirmRequest
	if readRemoteBody(r, &req) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	policyAction := remoteWorkPolicyAction(req.Action)
	need := remote.NeedFor(policyAction)
	audit := remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login}
	f, ok := s.workForms.take(req.Form)
	if !ok || f.session != sess.ID || f.loop != loopKey || f.lane != laneID || f.action != req.Action || !s.now().UTC().Before(f.expires) || (need != remote.NeedSession && need != remote.NeedPasskey) {
		audit.Outcome, audit.Reason = "refused", "review again"
		s.svc.Record(audit)
		remoteJSON(w, http.StatusOK, studioWorkActionReply{Result: &studioWorkActionResult{
			Outcome: "review_again",
			Text:    errStudioWorkReviewAgain.Error(),
			Retry:   true,
		}})
		return
	}
	target := loopKey + "/" + laneID
	if need == remote.NeedPasskey {
		if req.Challenge != f.challenge || len(req.Credential) == 0 {
			audit.Outcome, audit.Reason = "refused", remote.ErrBinding.Error()
			s.svc.Record(audit)
			remoteRefuse(w, http.StatusForbidden, remote.ErrBinding.Error()+". Nothing was changed.")
			return
		}
		got, err := s.svc.ConfirmFinish(sess.ID, peer, req.Challenge, f.digest, target, policyAction, bytes.NewReader(req.Credential))
		if err != nil {
			remoteRefuse(w, http.StatusForbidden, err.Error()+". Nothing was changed.")
			return
		}
		audit.Key = got.Key
	}
	res, err := s.studio.work.confirmAction(loopKey, laneID, f, remoteOrigin, device)
	if err != nil {
		audit.Outcome, audit.Reason = "failed", cutRunes(err.Error(), 120)
		s.svc.Record(audit)
		remoteRefuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	audit.Outcome = res.Outcome
	if res.Outcome != "done" {
		audit.Reason = cutRunes(res.Text, 120)
	}
	s.svc.Record(audit)
	remoteJSON(w, http.StatusOK, studioWorkActionReply{Result: &res})
}

func (s *remoteServer) prepareWorkCheckpoint(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, loopKey, laneID, device string) {
	var req studioWorkCheckpointPrepareRequest
	if readRemoteBody(r, &req) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	policyAction := remoteWorkPolicyAction(studioWorkCheckpointAction)
	if remote.NeedFor(policyAction) != remote.NeedPasskey {
		s.svc.Record(remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login, Outcome: "refused", Reason: "not available remotely"})
		remoteRefuse(w, http.StatusForbidden, "This action is not available from a remote device. Nothing was changed.")
		return
	}
	prep, code, err := s.studio.prepareWorkCheckpoint(r.Context(), loopKey, laneID, req)
	if err != nil {
		s.svc.Record(remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login, Outcome: "refused", Reason: "checkpoint prepare refused"})
		if code == http.StatusConflict {
			remoteJSON(w, http.StatusConflict, studioWorkCheckpointReply{
				SchemaVersion: studioSchemaVersion,
				Result: &studioWorkCheckpointResult{
					Outcome: "refused",
					Text:    err.Error(),
					Retry:   true,
				},
			})
			return
		}
		remoteRefuse(w, code, err.Error())
		return
	}
	token, err := panelRandom(32)
	if err != nil {
		remoteRefuse(w, http.StatusInternalServerError, "A review could not be prepared. Nothing was changed.")
		return
	}
	target := loopKey + "/" + laneID
	cid, opts, err := s.svc.ConfirmBegin(sess.ID, peer, prep.digest, target, policyAction)
	if err != nil {
		s.svc.Record(remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login, Outcome: "refused", Reason: "passkey begin refused"})
		remoteRefuse(w, http.StatusForbidden, err.Error())
		return
	}
	expires := prep.expires
	if exp := s.now().UTC().Add(remote.ChallengeTTL); exp.Before(expires) {
		expires = exp
	}
	s.checkpointForms.keep(token, studioWorkCheckpointForm{
		session:         sess.ID,
		loop:            loopKey,
		lane:            laneID,
		packet:          prep.packet,
		routeSource:     prep.routeSource,
		routeDigest:     prep.routeDigest,
		controlDigest:   prep.controlDigest,
		spawnSuccessor:  prep.spawnSuccessor,
		successorID:     prep.successorID,
		successorBranch: prep.successorBranch,
		successorAgent:  prep.successorAgent,
		maxActive:       prep.maxActive,
		maxPerDay:       prep.maxPerDay,
		strongerRoute:   prep.strongerRoute,
		digest:          prep.digest,
		challenge:       cid,
		expires:         expires,
	}, s.now().UTC())
	remoteJSON(w, http.StatusOK, studioWorkCheckpointReply{
		SchemaVersion: studioSchemaVersion,
		Preview: &studioWorkCheckpointPreview{
			Action:               studioWorkCheckpointAction,
			Loop:                 loopKey,
			Lane:                 laneID,
			Elevated:             true,
			Summary:              prep.summary,
			Digest:               prep.digest,
			Form:                 token,
			ExpiresAt:            expires,
			SpawnSuccessor:       prep.spawnSuccessor,
			SuccessorID:          prep.successorID,
			SuccessorBranch:      prep.successorBranch,
			StrongerRoute:        prep.strongerRoute,
			StrongerRouteWarning: prep.strongerWarning,
			Packet:               prep.packet,
		},
		Form:      token,
		Passkey:   true,
		Challenge: cid,
		Options:   opts,
	})
}

func (s *remoteServer) confirmWorkCheckpoint(w http.ResponseWriter, r *http.Request, peer remote.Peer, sess *remote.Session, loopKey, laneID, device string) {
	var req studioWorkCheckpointConfirmRequest
	if readRemoteBody(r, &req) != nil {
		remoteRefuse(w, http.StatusBadRequest, "refused")
		return
	}
	policyAction := remoteWorkPolicyAction(studioWorkCheckpointAction)
	audit := remote.AuditEntry{Action: policyAction, Loop: loopKey, Device: device, Login: peer.Login}
	if remote.NeedFor(policyAction) != remote.NeedPasskey {
		audit.Outcome, audit.Reason = "refused", "not available remotely"
		s.svc.Record(audit)
		remoteRefuse(w, http.StatusForbidden, "This action is not available from a remote device. Nothing was changed.")
		return
	}
	f, ok := s.checkpointForms.take(req.Form)
	if !ok || f.session != sess.ID || f.loop != loopKey || f.lane != laneID || !s.now().UTC().Before(f.expires) {
		audit.Outcome, audit.Reason = "refused", "review again"
		s.svc.Record(audit)
		remoteJSON(w, http.StatusOK, studioWorkCheckpointReply{
			SchemaVersion: studioSchemaVersion,
			Result: &studioWorkCheckpointResult{
				Outcome: "review_again",
				Text:    errStudioWorkReviewAgain.Error(),
				Retry:   true,
			},
		})
		return
	}
	target := loopKey + "/" + laneID
	if req.Challenge != f.challenge || len(req.Credential) == 0 {
		audit.Outcome, audit.Reason = "refused", remote.ErrBinding.Error()
		s.svc.Record(audit)
		remoteRefuse(w, http.StatusForbidden, remote.ErrBinding.Error()+". Nothing was changed.")
		return
	}
	got, err := s.svc.ConfirmFinish(sess.ID, peer, req.Challenge, f.digest, target, policyAction, bytes.NewReader(req.Credential))
	if err != nil {
		remoteRefuse(w, http.StatusForbidden, err.Error()+". Nothing was changed.")
		return
	}
	audit.Key = got.Key
	res, err := s.studio.confirmWorkCheckpoint(r.Context(), loopKey, laneID, f, req.ConfirmStrongerRoute, remoteOrigin, device)
	if err != nil {
		audit.Outcome, audit.Reason = "failed", "checkpoint confirm failed"
		s.svc.Record(audit)
		remoteRefuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	audit.Outcome = res.Outcome
	if res.Outcome != "done" {
		audit.Reason = res.Outcome
	}
	s.svc.Record(audit)
	remoteJSON(w, http.StatusOK, studioWorkCheckpointReply{
		SchemaVersion: studioSchemaVersion,
		Result:        &res,
	})
}
