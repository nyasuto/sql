# 進捗管理

## 完了タスク

### Task 0: プロジェクト基盤と検証環境の構築
- Go module初期化 (`github.com/yast/sql`)
- ディレクトリ構成作成: `cmd/sqldb/`, `internal/compiler/`, `internal/storage/`, `internal/vm/`, `internal/testutil/`, `docs/`
- エントリーポイント `cmd/sqldb/main.go` 作成
- 本家SQLite検証環境構築: `mattn/go-sqlite3` を導入し、`internal/testutil/sqlite_test.go` でCRUD操作の動作確認済み
- `Makefile` 作成: build, test, benchmark, quality, fmt, lint, clean ターゲット定義
- `README.md` 作成: プロジェクト概要、ディレクトリ構成、使い方を記載
- `make quality` 全パス確認済み
