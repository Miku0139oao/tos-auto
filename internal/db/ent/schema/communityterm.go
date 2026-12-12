package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// CommunityTerm 是社群術語表；主鍵為字串 term（schema.sql 的 term TEXT PRIMARY KEY）。
type CommunityTerm struct{ ent.Schema }

// Fields of CommunityTerm.
func (CommunityTerm) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").StorageKey("term").Immutable(),
		field.String("category").StorageKey("category").Default(""),
		field.String("meaning").StorageKey("meaning").Default(""),
		field.String("aliases").StorageKey("aliases").Default("[]"),
		field.String("examples").StorageKey("examples").Default(""),
		field.String("source").StorageKey("source").Default(""),
		field.String("era").StorageKey("era").Default(""),
		field.String("updated_at").StorageKey("updated_at").Default(""),
	}
}

// Indexes of CommunityTerm.
func (CommunityTerm) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("category").StorageKey("idx_community_terms_category"),
	}
}
