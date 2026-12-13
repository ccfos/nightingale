package models

import "gorm.io/gorm"

type LandingAlertEvent struct {
	ID               int64  `json:"id"`
	RuleName         string `json:"rule_name"`
	TargetIdent      string `json:"target_ident"`
	Severity         int    `json:"severity"`
	TriggerTime      int64  `json:"trigger_time"`
	FirstTriggerTime int64  `json:"first_trigger_time"`
}

type LandingAlertSnapshot struct {
	Total       int64               `json:"total"`
	Critical    int64               `json:"critical"`
	OldestSince int64               `json:"oldest_since"`
	Events      []LandingAlertEvent `json:"events" gorm:"-"`
}

type LandingAlertTransition struct {
	ID          int64  `json:"id"`
	Source      string `json:"source"`
	RuleName    string `json:"rule_name"`
	TargetIdent string `json:"target_ident"`
	Severity    int    `json:"severity"`
	Time        int64  `json:"time"`
}

// A nil scope means all groups (admin). An empty non-nil scope matches no groups.
func landingAlertGroupScope(query *gorm.DB, groupIDs []int64) *gorm.DB {
	if groupIDs == nil {
		return query
	}
	return query.Where("group_id IN ?", groupIDs)
}

const landingAlertOpening = `CASE WHEN first_trigger_time > 0 THEN first_trigger_time ELSE trigger_time END`

func LandingCurrentAlerts(db *gorm.DB, groupIDs []int64) (LandingAlertSnapshot, error) {
	out := LandingAlertSnapshot{Events: []LandingAlertEvent{}}
	summary := landingAlertGroupScope(db.Model(&AlertCurEvent{}), groupIDs)
	err := summary.Select(`COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN severity = 1 THEN 1 ELSE 0 END), 0) AS critical,
		COALESCE(MIN(CASE WHEN (` + landingAlertOpening + `) > 0 THEN (` + landingAlertOpening + `) END), 0) AS oldest_since`).Scan(&out).Error
	if err != nil || out.Total == 0 {
		return out, err
	}
	events := landingAlertGroupScope(db.Model(&AlertCurEvent{}), groupIDs)
	err = events.Select("id, rule_name, target_ident, severity, trigger_time, first_trigger_time").
		Order("CASE WHEN severity BETWEEN 1 AND 3 THEN severity ELSE 4 END, trigger_time DESC, id DESC").
		Limit(5).Find(&out.Events).Error
	return out, err
}

type landingAlertIdentity struct {
	groupID    int64
	incidentID string
	dispatchID string
	hash       string
	first      int64
	rowID      int64
}

type landingAlertLifecycle struct {
	opened         LandingAlertTransition
	openingIsFirst bool
	recovered      LandingAlertTransition
}

func (l *landingAlertLifecycle) addOpening(event LandingAlertTransition, first bool) {
	if event.Time <= 0 {
		return
	}
	if l.opened.ID == 0 || (first && !l.openingIsFirst) ||
		(first == l.openingIsFirst && (event.Time < l.opened.Time ||
			(event.Time == l.opened.Time && (event.Source < l.opened.Source ||
				(event.Source == l.opened.Source && event.ID < l.opened.ID))))) {
		l.opened = event
		l.openingIsFirst = first
	}
}

func (l *landingAlertLifecycle) addRecovery(event LandingAlertTransition) {
	if event.Time > 0 && (l.recovered.ID == 0 || event.Time < l.recovered.Time ||
		(event.Time == l.recovered.Time && event.ID < l.recovered.ID)) {
		l.recovered = event
	}
}

// LandingAlertTransitions returns opening and recovery observations for the given
// half-open reporting window. Repeated sends are observations of the same lifecycle.
func LandingAlertTransitions(db *gorm.DB, groupIDs []int64, start, end int64) (opened, recovered []LandingAlertTransition, err error) {
	lifecycles := map[landingAlertIdentity]*landingAlertLifecycle{}
	aliases := map[landingAlertIdentity]landingAlertIdentity{}

	for _, source := range []string{"history", "current"} {
		query := landingAlertGroupScope(db.Model(&AlertCurEvent{}), groupIDs)
		recovery := "0"
		if source == "history" {
			query = landingAlertGroupScope(db.Model(&AlertHisEvent{}), groupIDs).
				Where("last_eval_time >= ? AND last_eval_time < ?", start, end).
				Where("is_recovered = 1 OR first_trigger_time >= ? OR (incident_sequence = 1 AND trigger_time >= ?)", start, start)
			// Persisted retries carry the original LastEvalTime. Prefer the stored
			// recovery time when a legacy replay has a later evaluation timestamp.
			recovery = `CASE WHEN is_recovered <> 1 THEN 0
				WHEN recover_time > 0 THEN recover_time ELSE last_eval_time END`
		} else {
			query = query.Where("("+landingAlertOpening+") >= ? AND ("+landingAlertOpening+") < ?", start, end)
		}
		rows, queryErr := query.Select(`id, COALESCE(group_id, 0), COALESCE(incident_id, ''), COALESCE(dispatch_id, ''),
			COALESCE(hash, ''), COALESCE(incident_sequence, 0), COALESCE(first_trigger_time, 0), COALESCE(trigger_time, 0), COALESCE(rule_name, ''),
			COALESCE(target_ident, ''), COALESCE(severity, 0), ` + recovery).Rows()
		if queryErr != nil {
			return nil, nil, queryErr
		}
		for rows.Next() {
			var groupID, sequence, first, trigger, recoveredAt int64
			var incidentID, dispatchID, hash string
			event := LandingAlertTransition{Source: source}
			if err := rows.Scan(&event.ID, &groupID, &incidentID, &dispatchID, &hash, &sequence, &first, &trigger, &event.RuleName, &event.TargetIdent, &event.Severity, &recoveredAt); err != nil {
				rows.Close()
				return nil, nil, err
			}
			opening := first
			if opening <= 0 && recoveredAt == 0 && (sequence == 1 || (source == "current" && sequence == 0)) {
				opening = trigger
			}
			legacy := landingAlertIdentity{groupID: groupID, hash: hash, first: opening}
			if hash == "" || opening <= 0 {
				if dispatchID != "" {
					legacy = landingAlertIdentity{groupID: groupID, dispatchID: dispatchID}
				} else {
					legacy = landingAlertIdentity{groupID: groupID, rowID: event.ID}
				}
			}
			key := legacy
			if incidentID != "" {
				key = landingAlertIdentity{groupID: groupID, incidentID: incidentID}
				if prior, found := aliases[legacy]; !found {
					aliases[legacy] = key
				} else if prior != key {
					// Two modern lifecycles can share the legacy tuple. Keep them distinct.
					aliases[legacy] = landingAlertIdentity{}
				}
			}
			lifecycle := lifecycles[key]
			if lifecycle == nil {
				lifecycle = &landingAlertLifecycle{}
				lifecycles[key] = lifecycle
			}
			event.Time = opening
			lifecycle.addOpening(event, first > 0)
			event.Time = recoveredAt
			lifecycle.addRecovery(event)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
	}

	for legacy, key := range aliases {
		if old, current := lifecycles[legacy], lifecycles[key]; old != nil && current != nil {
			current.addOpening(old.opened, old.openingIsFirst)
			current.addRecovery(old.recovered)
			delete(lifecycles, legacy)
		}
	}
	for _, lifecycle := range lifecycles {
		if event := lifecycle.opened; event.Time >= start && event.Time < end {
			opened = append(opened, event)
		}
		if event := lifecycle.recovered; event.Time >= start && event.Time < end {
			recovered = append(recovered, event)
		}
	}
	return opened, recovered, nil
}
