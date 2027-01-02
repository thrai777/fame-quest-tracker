package server

import (
	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// questToAPI converts a domain quest to the generated API type
// (api/openapi.yaml is the schema source). Empty deadline/note
// and a nil delivery stay omitted, matching the JSON shape the
// domain type produced before the generated types existed.
func questToAPI(q domain.Quest) api.Quest {
	out := api.Quest{
		Id:     q.ID,
		Name:   q.Name,
		Points: q.Points,
		Route:  q.Route,
		Status: api.QuestStatus(q.Status),
	}
	if q.Deadline != "" {
		deadline := q.Deadline
		out.Deadline = &deadline
	}
	if q.Note != "" {
		note := q.Note
		out.Note = &note
	}
	if q.Delivery != nil {
		out.Delivery = &api.Delivery{
			Item:      q.Delivery.Item,
			Collected: q.Delivery.Collected,
			Required:  q.Delivery.Required,
		}
	}
	return out
}

// questsToAPI converts a quest list; the result is never nil so
// an empty list encodes as [] rather than null.
func questsToAPI(quests []domain.Quest) []api.Quest {
	out := make([]api.Quest, len(quests))
	for i, q := range quests {
		out[i] = questToAPI(q)
	}
	return out
}
