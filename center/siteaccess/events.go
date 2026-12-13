package siteaccess

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/toolkits/pkg/logger"
	"gorm.io/gorm/clause"
)

const (
	notifyWindow    = 10 * time.Minute
	notifyBatchSize = 500
)

type alertCandidates struct {
	AlertID int64     `json:"alertId"`
	RuleID  int64     `json:"ruleId"`
	People  []string  `json:"personIds"`
	Expires time.Time `json:"expiresAt"`
}

// QueueAlert saves the mapped subset of recipients selected by a native route;
// the control plane rechecks their actual notification grants before delivery.
func (s *Service) QueueAlert(ctx context.Context, alertID, ruleID int64, ids []int64) error {
	if !s.cfg.AlertPush || alertID <= 0 || ruleID <= 0 || len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	selected := slices.Clone(ids)
	slices.Sort(selected)
	selected = slices.Compact(selected)
	var people []string
	for chunk := range slices.Chunk(selected, notifyBatchSize) {
		var mapped []string
		if err := s.db.WithContext(ctx).Model(&models.SiteAccessUser{}).Where("local_id IN ?", chunk).Pluck("person_id", &mapped).Error; err != nil {
			return err
		}
		people = append(people, mapped...)
	}
	slices.Sort(people)
	if len(people) == 0 {
		return nil
	}
	now := time.Now()
	for chunk := range slices.Chunk(people, notifyBatchSize) {
		raw, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		key := digest(strconv.FormatInt(alertID, 10) + "\n" + strconv.FormatInt(ruleID, 10) + "\n" + string(raw))
		row := models.SiteAccessEvent{Key: key, AlertID: alertID, RuleID: ruleID, People: models.SiteAccessPayload(raw),
			ExpiresAt: now.Add(notifyWindow).Unix(), NextAt: now.Unix()}
		if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) loopEvents(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			batch, cancel := context.WithTimeout(ctx, 4*time.Second)
			if err := s.flushEvents(batch, time.Now()); err != nil && ctx.Err() == nil {
				logger.Warningf("site alert candidate synchronization failed: %v", err)
			}
			cancel()
		}
	}
}

func (s *Service) flushEvents(ctx context.Context, now time.Time) error {
	db := s.db.WithContext(ctx)
	if err := db.Where("expires_at <= ?", now.Unix()).Delete(&models.SiteAccessEvent{}).Error; err != nil {
		return err
	}
	var rows []models.SiteAccessEvent
	if err := db.Where("next_at <= ?", now.Unix()).Order("next_at").Limit(25).Find(&rows).Error; err != nil || len(rows) == 0 {
		return err
	}
	snapshot, err := s.projection(db, now, false)
	if err != nil {
		return err
	}
	active := make(map[string]bool, len(snapshot.People))
	for _, person := range snapshot.People {
		active[person.ID] = person.Active
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var candidates []string
		if err := json.Unmarshal([]byte(row.People), &candidates); err != nil {
			return err
		}
		approved := make([]string, 0, len(candidates))
		for _, grant := range snapshot.Grants {
			if grant.Channel == "notify" && grant.Active && !now.Before(grant.StartsAt) && now.Before(grant.EndsAt) &&
				active[grant.PersonID] && slices.Contains(candidates, grant.PersonID) && !slices.Contains(approved, grant.PersonID) {
				approved = append(approved, grant.PersonID)
			}
		}
		if len(approved) > 0 {
			err := s.post(ctx, "/api/site-control/agent/events", alertCandidates{AlertID: row.AlertID, RuleID: row.RuleID, People: approved, Expires: time.Unix(row.ExpiresAt, 0).UTC()})
			if err != nil {
				retry := now.Add(time.Duration(min(1<<max(0, min(row.Attempts, 6)), 60)) * time.Second)
				if updateErr := s.db.Model(&models.SiteAccessEvent{}).Where(&models.SiteAccessEvent{Key: row.Key}).
					Updates(map[string]any{"next_at": retry.Unix(), "attempts": row.Attempts + 1}).Error; updateErr != nil {
					return updateErr
				}
				return err
			}
		}
		if err := db.Delete(&row).Error; err != nil {
			return err
		}
	}
	return nil
}
