package accounts

const GrokQuotaName = "grok-build-subscription-quota.json"
const GrokQuotaSource = "grok:usage"

const GrokWeeklyBucket = "grok-weekly"
const GrokMonthlyBucket = "grok-monthly"

func LoadGrokQuota(dir string) (QuotaFile, error) {
	return loadQuotaFile(dir, GrokQuotaName, func(raw []byte) (QuotaFile, error) {
		return decodeDetailsQuotaFile(raw, validGrokQuota)
	})
}

func validGrokQuota(q QuotaFile) bool {
	if !validQuota(q) {
		return false
	}
	for _, e := range q.Entries {
		for _, a := range []*QuotaAttempt{&e.Attempt, e.Success} {
			if a == nil {
				continue
			}
			if !quotaTime(a.At) || len(a.Windows) != 0 {
				return false
			}
			if a.Reason != "" {
				continue
			}
			d := a.Details
			if d == nil || len(d.Buckets) != 1 || d.OrdinaryUsageAllowed != nil || d.Partial || d.Omitted != 0 {
				return false
			}
			b := d.Buckets[0]
			if len(b.Windows) != 1 || b.Windows[0].Name != "primary" || b.Credits != nil || b.Individual != nil || b.SpendControlReached != nil || b.Partial {
				return false
			}
			w := b.Windows[0]
			switch b.Key {
			case GrokWeeklyBucket:
				if w.DurationMinutes == nil || *w.DurationMinutes != 10080 {
					return false
				}
			case GrokMonthlyBucket:
				if w.DurationMinutes != nil {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func PublishGrokQuota(dir string, selected Entry, bound string, a QuotaAttempt, env []string, verify func() error) error {
	if selected.Provider != "cursor" || !validGrokQuota(QuotaFile{SchemaVersion: 2, Entries: []QuotaEntry{{ID: selected.ID, Revision: selected.Revision, Context: bound, Attempt: a, Success: successDetailsAttempt(a)}}}) {
		return ErrInvalid
	}
	return publishQuotaFile(dir, GrokQuotaName, selected, bound, a, env, verify, LoadGrokQuota, func(q QuotaFile) ([]byte, error) {
		return encodeDetailsQuotaFile(q, validGrokQuota)
	})
}
