# PRD: RDBMS (SQLiteクローン) エンジン開発と本家比較検証

## 1. プロジェクト概要

Go言語を用いてゼロからSQLiteライクなデータベースエンジンを構築し、本家のSQLiteと「出力の正確性」および「パフォーマンス」を比較・検証する。
開発の過程で得られたB-Treeや仮想マシンの実装ノウハウは、`docs/` ディレクトリ以下に技術ドキュメントとして体系的に出力させる。

## 2. タスクリスト

※ AIへの指示：以下のタスクを上から順に1つだけ実行し、完了したら `[x]` にマークして終了すること。

### Phase 1: 基盤構築（完了）

- [x] **Task 0: プロジェクト基盤と検証環境の構築**
  - `cmd/sqldb/`, `internal/`, `docs/` のディレクトリ構成を作成する。
  - 本家のSQLite（`mattn/go-sqlite3`）をテスト内で呼び出せる検証環境を構築する。
  - `Makefile` と `README.md` を作成する。

- [x] **Task 1: REPLとSQLコンパイラ（字句・構文解析）の実装**
  - 対話型プロンプトと、SQL文をASTに変換するパーサーを `internal/compiler/` に実装する。

- [x] **Task 2: 仮想マシン（VM）とページング（ストレージ）の実装**
  - 固定長ページの読み書きを行う `Pager` を `internal/storage/` に実装する。
  - `CREATE TABLE` / `INSERT` / `SELECT` を実行するVMを `internal/vm/` に実装する。

- [x] **Task 3: B-Tree構造の実装**
  - データをB-Tree構造（Leaf Node / Internal Node）でファイルに永続化・検索できるようにする。

### Phase 2: 検証・ドキュメント（完了）

- [x] **Task 4: 本家SQLiteとの出力比較テスト（Integration Test）の追加**
  - 自作エンジンと本家SQLiteに同一クエリを実行し、結果の完全一致を自動検証する（`make test-compare`）。

- [x] **Task 5: パフォーマンス・ベンチマークの実行と計測**
  - `testing.Benchmark` でINSERT/SELECTの性能比較を行う（`make benchmark`）。

- [x] **Task 6: 技術ドキュメントと検証レポートの生成（docs/）**
  - `docs/architecture.md`, `docs/file_format.md`, `docs/benchmark_report.md` を作成する。

### Phase 3: B-Tree完成・クエリ最適化

- [x] **Task 7: Internal Node 分割の実装**
  - Internal Node の再帰的分割ロジックを追加し、約4万件のINSERT上限を撤廃する。
  - 分割時の子ノードの親ポインタ更新を正しく行う。
  - 10万件INSERT のベンチマーク有効化と再計測。
  - 既存の比較テストに大規模データケース追加。

- [x] **Task 8: SELECT の B-Tree 最適化（プライマリキー検索の高速化）**
  - VMの `execSelect` でWHERE句を解析し、プライマリキーの等値条件（`id = N`）を検出する。
  - 該当する場合は `FindRowByKey` を使用してO(log n)検索に切り替える。
  - ベンチマーク再計測で効果を確認する。

### Phase 4: CRUD完成・性能改善

- [x] **Task 9: DELETE 文の実装**
  - Lexer/Parser に `DELETE FROM table WHERE ...` の対応を追加する。
  - VM に `execDelete` を実装する。
  - B-Tree からのセル削除ロジック（Leaf Node内のセル除去とバイトシフト）を実装する。
  - 本家SQLiteとの出力比較テストを追加する。

- [x] **Task 10: UPDATE 文の実装**
  - Lexer/Parser に `UPDATE table SET col = val WHERE ...` の対応を追加する。
  - VM に `execUpdate` を実装する。
  - 行の上書き（削除+再挿入、またはin-place更新）を実装する。
  - 本家SQLiteとの出力比較テストを追加する。

- [x] **Task 11: パフォーマンス改善（メモリ・CPU）**
  - セルオフセットテーブル導入: `leafCellOffset` の線形走査 O(n) を O(1) に改善する。
  - シリアライズバッファの再利用: `InsertRow` での `make([]byte, PageSize)` を `sync.Pool` 等で再利用する。
  - Leaf分割の効率化: ページ内バイト列の直接 `copy` で分割する。

### Phase 5: 発展的機能

- [x] **Task 12: ORDER BY の実装**
  - Parser に ORDER BY 句の解析を追加する。
  - VM でソート処理を実装する（プライマリキー順はB-Treeが保証、それ以外はインメモリソート）。

- [ ] **Task 13: テーブルカタログの永続化**
  - テーブル定義（Schema）をページ0等の特別なページに保存する。
  - DB再オープン時にカタログを復元し、既存テーブルへのアクセスを可能にする。

- [ ] **Task 14: トランザクション / WAL の実装**
  - BEGIN / COMMIT / ROLLBACK の対応を追加する。
  - Write-Ahead Logging による障害復旧の基盤を構築する。
