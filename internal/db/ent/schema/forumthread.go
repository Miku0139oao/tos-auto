// Package schema 定義 ent 實體，鏡射 internal/db/schema.sql 的實體表。
//
// 物理 schema（DDL、索引、FTS5、欄位增補）仍由 schema.sql 與 columnMigrations 管理；
// ent 只做型別安全的 CRUD，不負責 migration。因此每個欄位都以 StorageKey 精確對齊
// schema.sql 的欄名，且 DDL 等價性由 internal/db 的 TestEntSchemaMatchesSQL 守護
// （ent 對空資料庫建表後以 PRAGMA 與 schema.sql 逐欄比對）。
//
// 重新產生 client：go generate ./internal/db/ent/schema
package schema

//go:generate go run entgo.io/ent/cmd/ent generate --target .. .

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ForumThread 是巴哈討論串（第一樓）；回文存於 forum_replies（複合主鍵，維持 raw SQL）。
type ForumThread struct{ ent.Schema }

// Fields of ForumThread.
func (ForumThread) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("thread_id").Immutable(),
		field.String("title").StorageKey("title"),
		field.String("type").StorageKey("type").Default(""),
		field.String("subboard").StorageKey("subboard").Default(""),
		field.String("author").StorageKey("author").Default(""),
		field.String("posted_at").StorageKey("posted_at").Default(""),
		field.Int("gp").StorageKey("gp").Default(0),
		field.Int("replies").StorageKey("replies").Default(0),
		field.Bool("pinned").StorageKey("pinned").Default(false),
		field.String("body").StorageKey("body").Default(""),
		field.Int("body_len").StorageKey("body_len").Default(0),
		field.String("url").StorageKey("url").Default(""),
		field.String("fetched_at").StorageKey("fetched_at").Default(""),
	}
}

// Indexes of ForumThread.
func (ForumThread) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("type").StorageKey("idx_forum_threads_type"),
		index.Fields("posted_at").StorageKey("idx_forum_threads_posted"),
	}
}
