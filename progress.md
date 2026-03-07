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

### Task 1: REPLとSQLコンパイラ（字句・構文解析）の実装
- Lexer（字句解析器）を `internal/compiler/lexer.go` に実装: SELECT, INSERT, CREATE TABLE, 比較演算子, 文字列・整数リテラル, 大文字小文字非区別対応
- Token定義を `internal/compiler/token.go` に実装: SQLキーワード、演算子、リテラル型
- AST（抽象構文木）を `internal/compiler/ast.go` に定義: SelectStatement, InsertStatement, CreateTableStatement, 各種Expression
- Parser（構文解析器）を `internal/compiler/parser.go` に実装: SELECT/INSERT/CREATE TABLE文の解析、WHERE句（AND/OR/比較演算子）対応
- REPL（対話型プロンプト）を `cmd/sqldb/main.go` に実装: メタコマンド(.exit)対応、SQL入力をパースして結果表示
- Lexer/Parserのテスト（11テストケース）を作成し全パス確認
- `make quality` 全パス確認済み

### Task 2: 仮想マシン（VM）とページング（ストレージ）の実装
- Pager（ページ管理）を `internal/storage/pager.go` に実装: 固定長4096バイトページの読み書き、ファイルI/O、メモリページャー対応
- テーブル・行のシリアライズを `internal/storage/table.go` に実装: Schema定義、Row/Value型、INTEGER(4bytes)/TEXT(可変長)のシリアライズ・デシリアライズ、ページ内逐次格納
- VM（仮想マシン）を `internal/vm/vm.go` に実装: CREATE TABLE/INSERT/SELECTの実行、WHERE句評価（比較演算子、AND/OR）、テーブルカタログ管理
- REPLをVMと統合: `cmd/sqldb/main.go` でSQL実行結果をパイプ区切りで表示、ファイル指定オプション対応
- Pagerテスト（メモリ・ファイル・MaxPages・シリアライズ・テーブル操作: 5テスト）作成・全パス
- VMテスト（CREATE TABLE・INSERT・SELECT・WHERE・カラム指定・文字列比較・100件INSERT: 8テスト）作成・全パス
- `make quality` 全パス確認済み
