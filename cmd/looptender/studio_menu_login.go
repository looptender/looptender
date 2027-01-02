package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const (
	studioActionSetMenuLogin    = "set_menu_start_at_login"
	studioActionMenuLoginNotNow = "answer_menu_start_at_login_not_now"

	studioMenuLoginUnreadable = "The saved Start at login setting cannot be read, so Looptender left it as it is. To turn it off, use the menu or run looptender menu login off."
	studioMenuLoginNewer      = "The Start at login setting was saved by a newer Looptender, so this build left it as it is. To turn it off, use the menu or run looptender menu login off."
	studioMenuLoginOffAsked   = "The saved Start at login setting cannot be read. Off was asked for: the menu removes itself from Login Items the next time it runs."
	studioMenuLoginPersonOnly = "Turning on Start at login, or answering its question, needs a person's own local Studio session."
)

type studioMenuLoginSettings struct {
	Offered      bool   `json:"offered"`
	StartAtLogin bool   `json:"startAtLogin"`
	Asked        bool   `json:"asked"`
	Problem      string `json:"problem,omitempty"`
	CanTurnOff   bool   `json:"canTurnOff,omitempty"`
}

func studioMenuLoginProblem(st *menuLoginState) string {
	switch {
	case st.Problem == "":
		return ""
	case st.OffRequested:
		return studioMenuLoginOffAsked
	case st.Problem == menuLoginProblemNewer:
		return studioMenuLoginNewer
	default:
		return studioMenuLoginUnreadable
	}
}

func studioMenuLogin(panelDir string, canTurnOff bool, now time.Time) *studioMenuLoginSettings {
	if !menuLoginOffered() {
		return nil
	}
	settleMenuLoginOff(panelDir, now)
	st := readMenuLoginState(panelDir)
	problem := studioMenuLoginProblem(st)
	return &studioMenuLoginSettings{
		Offered:      true,
		StartAtLogin: st.StartAtLogin,
		Asked:        st.Asked,
		Problem:      problem,
		CanTurnOff:   canTurnOff && problem == "",
	}
}

func menuLoginDigest(dir string) string {
	st := readMenuLoginState(dir)
	sum := sha256.Sum256([]byte(fmt.Sprintf("menu-login\non=%v\nasked=%v\nproblem=%s\n", st.StartAtLogin, st.Asked, st.Problem)))
	return hex.EncodeToString(sum[:])
}

func studioMenuLoginAction(action string) bool {
	return action == studioActionSetMenuLogin || action == studioActionMenuLoginNotNow
}

func (c *panelChanges) pendingMenuLoginOff(session, token string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for v, f := range c.forms {
		if len(v) == len(token) && subtle.ConstantTimeCompare([]byte(v), []byte(token)) == 1 {
			return f.session == session && f.key == "studio-settings" && f.studioSettings != nil && f.studioSettings.action == studioActionSetMenuLogin && !f.studioSettings.enabled
		}
	}
	return false
}

func (c *panelChanges) prepareStudioMenuLogin(session string, req studioSettingsActionRequest, dir string, now time.Time) panelChangeReply {
	if !menuLoginOffered() {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: menuLoginNotOffered + " Nothing was changed."}}
	}
	settleMenuLoginOff(dir, now)
	st := readMenuLoginState(dir)
	if st.Problem != "" {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: studioMenuLoginProblem(st) + " Nothing was changed."}}
	}
	var title, confirmLabel string
	var lines []dockText
	enabled := false
	switch {
	case req.Action == studioActionMenuLoginNotNow:
		title, confirmLabel = "Do not start the menu at login", "Not now"
		lines = []dockText{txt("The Looptender menu will not start when you log in, and you are not asked again."), txt("You can turn it on later here or in the menu.")}
	case *req.Enabled:
		if installedMenuApp() == "" {
			return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: menuLoginNoApp}}
		}
		enabled = true
		title, confirmLabel = "Start the menu at login", "Turn on"
		lines = []dockText{txt(menuLoginQuestion), txt(menuLoginQuestionMore), txt("The menu adds itself to Login Items in System Settings the next time it runs.")}
	default:
		title, confirmLabel = "Stop starting the menu at login", "Turn off"
		lines = []dockText{txt("The menu removes itself from Login Items in System Settings the next time it runs. Your loops keep running either way.")}
	}
	token, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "unavailable", Text: "A review could not be created. Nothing was changed."}}
	}
	digest := menuLoginDigest(dir)
	expires := now.Add(panelHoldFormTTL)
	c.keep(token, panelForm{
		session: session,
		key:     "studio-settings",
		action:  req.Action,
		digest:  digest,
		expires: expires,
		studioSettings: &panelStudioSettingsReview{
			action:        req.Action,
			enabled:       enabled,
			beforeDigest:  digest,
			beforeEnabled: st.StartAtLogin,
		},
	})
	return panelChangeReply{
		Preview: &panelPreview{
			Action:    req.Action,
			Key:       "settings",
			Title:     title,
			Lines:     lines,
			Confirm:   confirmLabel,
			Form:      token,
			ExpiresAt: expires,
			Lost:      "The Start at login setting could not be updated.",
			Refused:   "The Start at login review expired or changed. Review again.",
		},
	}
}

func (c *panelChanges) confirmStudioMenuLogin(session string, rev *panelStudioSettingsReview, dir string, now time.Time) panelChangeReply {
	person := c.isPersonStudioSession(session)
	off := rev.action == studioActionSetMenuLogin && !rev.enabled
	if !off && (!person || c.controlsOnly) {
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: studioMenuLoginPersonOnly + " Nothing was changed."}}
	}
	settleMenuLoginOff(dir, now)
	if menuLoginDigest(dir) != rev.beforeDigest {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The Start at login setting changed since this review was prepared. Review again.", Retry: true}}
	}
	change := menuLoginChange{answer: true, from: menuLoginFromStudio}
	if rev.action == studioActionSetMenuLogin {
		on := rev.enabled
		change = menuLoginChange{on: &on, from: menuLoginFromStudio}
	}
	st, err := setMenuLogin(dir, change, person, now)
	switch {
	case errors.Is(err, errMenuLoginNoApp):
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: menuLoginNoApp}}
	case errors.Is(err, errMenuLoginNotPerson):
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: studioMenuLoginPersonOnly + " Nothing was changed."}}
	case err != nil:
		return panelChangeReply{Result: &panelResult{Outcome: "failed", Text: "The Start at login setting could not be saved."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: menuLoginSentence(st)}}
}
