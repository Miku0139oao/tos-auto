//go:build tools

// 本檔只為 go mod tidy 保留 ent codegen CLI 的依賴（cobra、atlas…），
// 讓 go generate ./internal/db/ent/schema 能直接使用模組內的 ent 版本。
// 一般建置不會編譯此檔。
package ent

import _ "entgo.io/ent/cmd/ent"
