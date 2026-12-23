package main

import "github.com/looptender/looptender/internal/telegram"

func doctorTelegram(r *doctorReport, selectedDirectory string) {
	dir, err := resolveTelegramDir(selectedDirectory)
	if err != nil {
		r.add("telegram.pairing", "unavailable", "The local Telegram pairing directory could not be resolved.", "Check the selected Telegram directory and user directory settings.")
		return
	}
	_, paired, err := telegram.LoadPairing(dir)
	if err != nil {
		r.add("telegram.pairing", "unavailable", "Saved Telegram pairing could not be read or validated.", "Inspect private Telegram state; no pairing or token was changed.")
	} else if !paired {
		r.add("telegram.pairing", "warning", "No saved Telegram pairing was found in the selected directory.", "Use telegram setup when you intend to pair this device.")
	} else {
		r.add("telegram.pairing", "ok", "Saved Telegram pairing validates locally; remote authorization is unverified.", "")
	}
	switch telegram.TokenFileProblem(dir) {
	case "":
		r.add("telegram.token_file", "ok", "A private saved Telegram token file holds a well-formed token; whether Telegram accepts it is unverified here.", "")
	case telegram.NoticesTokenNotPrivate:
		r.add("telegram.token_file", "error", "The saved Telegram token file can be read by others or is not owned by this user, so it is not used.", "Run chmod 600 on token.env in the Telegram state directory, or telegram setup again.")
	case telegram.NoticesTokenMalformed:
		r.add("telegram.token_file", "error", "The saved Telegram token file does not hold a well-formed bot token, so it is not used.", "Run telegram setup again. Do not paste tokens into diagnostic reports.")
	case telegram.NoticesTokenUnreadable:
		r.add("telegram.token_file", "error", "The saved Telegram token file cannot be read or holds no token, so no notice can use it.", "Run telegram setup again. Do not paste tokens into diagnostic reports.")
	default:
		r.add("telegram.token_file", "warning", "A regular saved Telegram token file is not available; environment credentials were not inspected.", "Check your intended token source. Do not paste tokens into diagnostic reports.")
	}
	if telegram.TokenFromEnvironment() {
		r.add("telegram.token_env", "warning", telegram.TokenEnv+" is set in this environment and overrides the saved token file.", "Unset it unless you mean every command run here to use that bot.")
	}
	if s := telegram.InspectNotices(dir); !s.CannotSend() {
		doctorTelegramNotices(r, s)
	}
	doctorTelegramPoller(r, dir)
	r.add("telegram.delivery", "unavailable", "Telegram delivery and polling health were not checked; no network request was made.", "Use telegram test only when you intend to send a test alert. Polling must be run separately for incoming controls.")
}

func doctorTelegramPoller(r *doctorReport, dir string) {
	state, command := telegramServiceState()
	if state == serviceLoadedUntilRestart {
		r.add("telegram.service", "warning", "The Telegram poller's service was loaded by an earlier version and is not expected to load again after a restart.", "Install it again, yourself, in Terminal: "+command)
	}
	switch v := telegramPollerStatus(dir); v.State {
	case pollerCurrent:
		r.add("telegram.poller", "ok", "A Telegram poller is running on the installed build, so Resume, Pause and Stop from the phone are read.", "")
		return
	case pollerOlder:
		r.add("telegram.poller", "warning", "A Telegram poller is running, but "+telegramPollerOlderText(v)+".", "Restart it so the phone's commands reach the installed build.")
		return
	}
	if state == serviceAbsent {
		r.add("telegram.poller", "warning", "The Telegram poller's service is installed but not loaded, for example after a restart: taps on the phone do nothing until it runs.", "Load it yourself, in Terminal: "+command)
		return
	}
	r.add("telegram.poller", "warning", "No Telegram poller is running: taps on the phone do nothing until one runs.", "Run "+telegramInstallCommand()+" once (yourself, in Terminal), or looptender telegram poll in a terminal.")
}
