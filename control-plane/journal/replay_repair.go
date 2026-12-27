package journal

import (
	"context"
	"fmt"
)

// repairReplayAnomalies appends the idempotent repair record for each anomaly
// exposed by replay. Existing records are recognized by their action and
// observation, so a cached replay or a restart does not append another row.
func (e *Engine) repairReplayAnomalies(ctx context.Context, st *State) (bool, error) {
	if st == nil || len(st.ReplayAnomalies) == 0 {
		return false, nil
	}
	changed := false
	for _, anomaly := range st.ReplayAnomalies {
		observation := fmt.Sprintf(
			"replay anomaly: intent seq %d, kept outcome seq %d, duplicate outcome seq %d",
			anomaly.IntentSeq, anomaly.KeptOutcomeSeq, anomaly.DuplicateOutcomeSeq)
		known := false
		for _, repair := range st.Repairs {
			if repair.Action == "replay_anomaly" && repair.Observation == observation {
				known = true
				break
			}
		}
		if known {
			continue
		}
		ev, err := NewEvent(st.RunID, KindRepair, RepairPayload{
			Observation: observation, Action: "replay_anomaly",
		})
		if err != nil {
			return changed, err
		}
		ev.IdempotencyKey = fmt.Sprintf("replay_anomaly:%s:%d:%d:%d",
			st.RunID, anomaly.IntentSeq, anomaly.KeptOutcomeSeq, anomaly.DuplicateOutcomeSeq)
		_, created, err := e.AppendIdempotent(ctx, ev)
		if err != nil {
			return changed, err
		}
		changed = changed || created
	}
	return changed, nil
}
