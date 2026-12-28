# バックログ — 次期スプリント（Task 23〜34）

## 現状分析

Task 0〜22 完了。CRUD + ORDER BY + LIMIT/OFFSET + NULL + LIKE + トランザクション/WAL + カタログ永続化 + 集約関数 + DROP TABLE が実装済み。

### パフォーマンス現況

| 操作 | 自作 vs SQLite | 状態 |
|------|---------------|------|
| INSERT 1万件 | 1.2倍遅い | ほぼ同等 |
| キー検索 | **8.9倍速い** | SQLiteを大幅に上回る |
| フルスキャン | **3.2倍速い** | SQLiteを上回る |
| PK範囲スキャン | **3.6倍速い** | SQLiteを上回る |
| **非PKフィルタ** | **6.1倍遅い** | **最大のボトルネック** |

### 機能ギャップ（本家SQLiteとの差分）

| 機能 | 優先度 | 理由 |
|------|--------|------|
| セカンダリインデックス | 高 | 非PKフィルタが6.1倍遅い直接原因 |
| GROUP BY / HAVING | 高 | 集約関数は実装済みだがグルーピングなし |
| 算術式評価（SELECT a+b） | 高 | 基本的なSQL機能 |
| DISTINCT | 中 | 基本的なSQL機能 |
| AS（エイリアス） | 中 | 基本的なSQL機能 |
| JOIN | 中 | 複数テーブル結合は実用に必須 |
| IN / BETWEEN 演算子 | 中 | よく使うWHERE構文 |
| サブクエリ | 低 | JOINが先 |
| ALTER TABLE | 低 | スキーマ変更 |
| FLOAT/REAL型 | 低 | 現状はINTEGER/TEXTのみ |

---

## タスク定義

Worker AI は以下のタスクを上から順に1つずつ実行すること。
各タスクは「テスト作成 → 実装 → make quality」のサイクルで完結する。
タスク完了時は `progress.md` に記録すること。

---

### Task 23: 算術式・式評価の実装

**目的**: SELECT句やWHERE句で `a + b`, `a * 2`, `price - discount` 等の算術式を使えるようにする。

#### Step 1: Lexer/AST拡張

- `internal/compiler/token.go` に算術演算子トークンを追加: `+`(`TokenPlus`), `-`(`TokenMinus`), `*` は既存の `TokenStar` を算術にも使用, `/`(`TokenSlash`), `%`(`TokenPercent`)
- `internal/compiler/lexer.go` に `+`, `-`, `/`, `%` のスキャンを追加
- `internal/compiler/ast.go`: `BinaryExpr` を算術演算にも対応させる（既存の比較演算と共存。Op フィールドで区別）

#### Step 2: Parser — 演算子優先順位の実装

- `internal/compiler/parser.go` に Pratt parser 方式の優先順位解析を導入:
  - 最低: `OR`
  - 低: `AND`
  - 中: 比較演算子 (`=`, `!=`, `<`, `>`, `<=`, `>=`, `IS`, `LIKE`)
  - 高: `+`, `-`
  - 最高: `*`, `/`, `%`
- `parsePrimaryExpression` でリテラル・カラム名・関数呼び出し・括弧式を返す
- パーサーテスト追加: `SELECT a + b FROM t`, `SELECT a * 2 + 1 FROM t`, `WHERE a + b > 10`

#### Step 3: VM式評価

- `internal/vm/vm.go` の `resolveValue` または新設 `evalExpr` で算術 `BinaryExpr` を評価
  - `+`, `-`, `*`, `/`, `%` は INTEGER 同士の場合のみ計算（ゼロ除算はエラー）
  - 結果は `Value{Type: "INTEGER", IntVal: ...}` として返却
- SELECT句で式を評価し結果を返却
- WHERE句でも算術式を含む条件を評価可能にする
- VMテスト追加: 算術式SELECT、算術式WHERE、ゼロ除算エラー

#### Step 4: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareArithmetic` を追加
  - `SELECT a + b FROM t`, `SELECT a * 2 FROM t`, `WHERE a + b > 10`

#### 完了条件
- `make quality` 全パス

---

### Task 24: SELECT AS（エイリアス）の実装

**目的**: `SELECT name AS n, age AS a FROM t` でカラム名にエイリアスを付与できるようにする。

#### Step 1: AST/Parser拡張

- `internal/compiler/ast.go` に `SelectColumn` 構造体を追加: `{Expr Expression, Alias string}`
- `SelectStatement.Columns` の型を `[]Expression` から `[]SelectColumn` に変更
- `internal/compiler/parser.go`: SELECT句で `expr [AS alias]` パターンを解析
- **重要**: 既存の `execSelect` / `execSelectAggregate` / テストで `Columns` を参照している箇所を全て `SelectColumn.Expr` に変更
- パーサーテスト追加: `SELECT name AS n FROM t`, `SELECT COUNT(*) AS cnt FROM t`

#### Step 2: VM拡張

- `internal/vm/vm.go`: `Result` のカラム名にエイリアスを使用
  - エイリアスがあればエイリアス、なければ元のカラム名（`IdentExpr` なら名前、式なら文字列表現）
- VMテスト追加: エイリアス付きSELECT

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareSelectAlias` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 25: DISTINCT の実装

**目的**: `SELECT DISTINCT col FROM t` で重複行を除去する。

#### Step 1: AST/Parser拡張

- `internal/compiler/ast.go`: `SelectStatement` に `Distinct bool` フィールドを追加
- `internal/compiler/parser.go`: `SELECT` の直後に `DISTINCT` があれば `Distinct = true`
- `internal/compiler/token.go`: `DISTINCT` キーワードを追加
- パーサーテスト追加: `SELECT DISTINCT col FROM t`

#### Step 2: VM拡張

- `internal/vm/vm.go`: WHERE/ORDER BY/LIMIT 適用後に重複除去
  - 行の全カラム値を文字列連結してキーにした `map[string]bool` で重複判定
  - DISTINCT は LIMIT/OFFSET の前に適用
- VMテスト追加: DISTINCT基本、ORDER BY + DISTINCT、集約関数 + DISTINCT

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareDistinct` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 26: GROUP BY の実装

**目的**: `SELECT col, COUNT(*) FROM t GROUP BY col` でグルーピングと集約を可能にする。

**前提**: Task 23（式評価）が完了していること。

#### Step 1: AST/Parser拡張

- `internal/compiler/token.go`: `GROUP` キーワードを追加（`BY` は既存か確認）
- `internal/compiler/ast.go`: `SelectStatement` に `GroupBy []Expression` フィールドを追加
- `internal/compiler/parser.go`: `GROUP BY col1, col2` を解析（WHERE の後、ORDER BY の前）
- パーサーテスト追加: `SELECT col, COUNT(*) FROM t GROUP BY col`

#### Step 2: VM — グルーピングエンジン

- `internal/vm/vm.go` に `execSelectGroupBy` メソッドを追加
- 処理フロー:
  1. フルスキャン → WHERE フィルタ
  2. GROUP BY キーの値で `map[string][]*Row` にグルーピング
  3. 各グループに対して SELECT カラムを評価:
     - 集約関数（COUNT/SUM/AVG/MIN/MAX）: グループ内の行に対して計算
     - 非集約カラム: グループキーの値を使用
  4. ORDER BY, LIMIT/OFFSET 適用
- VMテスト追加:
  - 単一カラム GROUP BY + COUNT
  - GROUP BY + SUM/AVG
  - GROUP BY + 複数集約関数
  - 複数カラム GROUP BY

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareGroupBy` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 27: HAVING の実装

**目的**: `SELECT col, COUNT(*) FROM t GROUP BY col HAVING COUNT(*) > 5` でグループフィルタリングを可能にする。

**前提**: Task 26（GROUP BY）が完了していること。

#### Step 1: AST/Parser拡張

- `internal/compiler/token.go`: `HAVING` キーワードを追加
- `internal/compiler/ast.go`: `SelectStatement` に `Having Expression` フィールドを追加
- `internal/compiler/parser.go`: `HAVING expr` を解析（GROUP BY の後、ORDER BY の前）
- パーサーテスト追加

#### Step 2: VM拡張

- `internal/vm/vm.go`: `execSelectGroupBy` 内で GROUP BY 集約後に HAVING 条件でフィルタリング
- 各グループの集約結果行に対して `evalWhere` 相当の評価を実施
  - HAVING 条件で使われる集約関数を評価するために、集約結果を一時的に `Row` に格納
- VMテスト追加: HAVING + COUNT, HAVING + SUM, HAVING で全グループ除外

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareHaving` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 28: CREATE INDEX — セカンダリインデックス基盤

**目的**: `CREATE INDEX idx ON t(col)` でセカンダリインデックスを作成する基盤を構築する。非PKフィルタが6.1倍遅い問題の根本解決の第一歩。

#### Step 1: AST/Parser

- `internal/compiler/ast.go` に `CreateIndexStatement` を追加: `{IndexName, TableName string, Columns []string}`
- `internal/compiler/token.go`: `INDEX` キーワードを追加
- `internal/compiler/parser.go`: `CREATE INDEX idx ON table(col1, col2)` を解析
- パーサーテスト追加

#### Step 2: インデックスストレージ構造

- `internal/storage/index.go` を新規作成
- セカンダリインデックス用の B-Tree 構造:
  - Leaf セル: インデックスキー値（INTEGER or TEXT）+ プライマリキー（uint32）
  - キーの比較: インデックスカラムの値で比較、同値の場合はプライマリキーで比較（一意性保証）
- `Index` 構造体: `{Name string, TableName string, Columns []string, RootPage uint32, Pager *Pager}`
- `Index.Insert(indexKeyValues []Value, primaryKey uint32)` メソッド
- `Index.Find(indexKeyValues []Value) ([]uint32, error)` メソッド — マッチするプライマリキー群を返却
- テスト追加: インデックスB-Treeへの挿入・検索・重複値の処理

#### Step 3: カタログへのインデックス登録

- `internal/storage/catalog.go` にインデックスエントリのシリアライズ/デシリアライズを追加
- `internal/vm/vm.go`: `execCreateIndex` でインデックスB-Treeを作成し、既存の行データからインデックスを構築、カタログに保存
- VMテスト追加: CREATE INDEX + インデックスの永続化確認

#### 完了条件
- `make quality` 全パス

---

### Task 29: セカンダリインデックスの書き込み連動

**目的**: INSERT / UPDATE / DELETE 時にセカンダリインデックスを自動更新する。

**前提**: Task 28（CREATE INDEX基盤）が完了していること。

#### Step 1: INSERT連動

- `internal/vm/vm.go`: `execInsert` でテーブルにINSERT後、該当テーブルの全インデックスにエントリを追加
- `updateIndexes(tableName string, row *Row, primaryKey uint32)` ヘルパー関数を追加
- テスト追加: INSERT後にインデックスB-Treeに正しいエントリが存在することを確認

#### Step 2: DELETE連動

- `internal/vm/vm.go`: `execDelete` でテーブルからDELETE時、インデックスからもエントリを削除
- `removeFromIndexes(tableName string, row *Row, primaryKey uint32)` ヘルパー関数を追加
- テスト追加: DELETE後にインデックスからエントリが除去されていることを確認

#### Step 3: UPDATE連動

- `internal/vm/vm.go`: `execUpdate` のDELETE+INSERT方式でインデックスも連動更新（既存のDELETE→INSERT方式なら自動的に連動するが、明示的にテスト）
- テスト追加: UPDATE後のインデックス整合性確認

#### 完了条件
- `make quality` 全パス

---

### Task 30: セカンダリインデックスを使ったクエリ最適化

**目的**: WHERE句でインデックス付きカラムが使われた場合、インデックススキャンに切り替えてフルスキャンを回避する。

**前提**: Task 29（インデックス書き込み連動）が完了していること。

#### Step 1: インデックス選択ロジック

- `internal/vm/vm.go` に `chooseIndex(tableName string, where Expression) *Index` 関数を追加
- WHERE句の等値条件（`col = val`）がインデックスカラムと一致するかチェック
- 一致する場合、そのインデックスを返却

#### Step 2: インデックススキャン実行

- `execSelect` の冒頭で `chooseIndex` を呼び、インデックスがあれば:
  1. インデックスB-Treeからマッチするプライマリキーリストを取得
  2. 各プライマリキーでテーブルB-Treeから `FindRowByKey` で行データ取得
  3. 残りのWHERE条件を評価
- テスト追加: インデックス付きカラムでのWHERE検索が正しい結果を返し、フルスキャンより速いことを確認

#### Step 3: ベンチマーク

- `internal/testutil/benchmark_test.go` に非PKカラムでのインデックス有り/なし比較ベンチマークを追加
- `docs/benchmark_report.md` を更新

#### Step 4: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareSecondaryIndex` を追加

#### 完了条件
- `make quality` 全パス
- 非PKフィルタの性能が改善されていること

---

### Task 31: INNER JOIN の実装

**目的**: `SELECT a.col, b.col FROM a INNER JOIN b ON a.id = b.a_id` で2テーブル結合を可能にする。

#### Step 1: AST/Parser拡張

- `internal/compiler/token.go`: `JOIN`, `INNER`, `ON` キーワードを追加
- `internal/compiler/ast.go`:
  - `JoinClause` 構造体を追加: `{Table string, Type string, On Expression}`
  - `SelectStatement` に `Joins []JoinClause` フィールドを追加
  - テーブル修飾カラム名 `TableRef` を `IdentExpr` に追加（`t.col` → `IdentExpr{Table: "t", Name: "col"}`）
- `internal/compiler/parser.go`:
  - `FROM t1 [INNER] JOIN t2 ON condition` を解析
  - `ident.ident` パターンで `IdentExpr{Table, Name}` を生成
- パーサーテスト追加

#### Step 2: VM — Nested Loop Join

- `internal/vm/vm.go` に `execSelectJoin` メソッドを追加
- 処理フロー:
  1. 左テーブルの全行スキャン
  2. 各左行に対して右テーブルの全行スキャン（Nested Loop）
  3. ON条件で結合判定
  4. マッチした行を結合行として結果に追加
- テーブル修飾カラム名の解決: `t.col` → テーブル `t` のカラム `col` の値
- VMテスト追加: 基本JOIN、WHERE付きJOIN、3行×3行のJOIN

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareInnerJoin` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 32: LEFT JOIN の実装

**目的**: `SELECT a.col, b.col FROM a LEFT JOIN b ON a.id = b.a_id` で左外部結合を可能にする。

**前提**: Task 31（INNER JOIN）が完了していること。

#### Step 1: AST/Parser拡張

- `internal/compiler/token.go`: `LEFT`, `OUTER` キーワードを追加
- `internal/compiler/parser.go`: `LEFT [OUTER] JOIN` を解析し `JoinClause{Type: "LEFT"}` を生成
- パーサーテスト追加

#### Step 2: VM拡張

- `internal/vm/vm.go`: `execSelectJoin` に LEFT JOIN ロジックを追加
  - 左テーブルの各行に対して右テーブルに1つもマッチしない場合、右側を全てNULLで埋めた行を生成
  - `matched` フラグで左行のマッチ有無を追跡
- VMテスト追加: LEFT JOIN基本、マッチなし行のNULL確認、WHERE付きLEFT JOIN

#### Step 3: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareLeftJoin` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 33: IN / NOT IN / BETWEEN 演算子の実装

**目的**: `WHERE col IN (1, 2, 3)` や `WHERE col BETWEEN 10 AND 20` を使えるようにする。

#### Step 1: AST拡張

- `internal/compiler/ast.go`:
  - `InExpr` 構造体を追加: `{Expr Expression, Values []Expression, Not bool}`
  - `BetweenExpr` 構造体を追加: `{Expr Expression, Low Expression, High Expression, Not bool}`

#### Step 2: Lexer/Parser拡張

- `internal/compiler/token.go`: `IN`, `BETWEEN` キーワードを追加
- `internal/compiler/parser.go`:
  - `parseComparison` で `expr [NOT] IN (val1, val2, ...)` を解析
  - `parseComparison` で `expr [NOT] BETWEEN low AND high` を解析
- パーサーテスト追加: IN基本、NOT IN、BETWEEN基本、NOT BETWEEN

#### Step 3: VM拡張

- `internal/vm/vm.go`: `evalWhere` に `InExpr` / `BetweenExpr` ケースを追加
  - IN: 値リストの各要素と比較し、一致があれば true
  - NOT IN: IN の否定
  - BETWEEN: `low <= expr <= high` の範囲チェック
  - NOT BETWEEN: BETWEEN の否定
  - **最適化**: BETWEEN でプライマリキーが対象の場合、`ScanRowsInRange` に切り替え可能（オプション）
- VMテスト追加: IN基本、NOT IN、BETWEEN基本、NOT BETWEEN、文字列でのIN

#### Step 4: 本家比較テスト

- `internal/testutil/compare_test.go` に `TestCompareInBetween` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 34: ベンチマーク再計測とドキュメント更新

**目的**: 全タスク完了後のパフォーマンス状況を計測し、ドキュメントを最新化する。

#### Step 1: ベンチマーク実行

- `make benchmark` で全ベンチマークを実行
- 特に非PKフィルタのインデックス有無による性能差を計測
- 新しいベンチマークがあれば追加（GROUP BY、JOIN等の性能計測）

#### Step 2: ドキュメント更新

- `docs/benchmark_report.md` をベンチマーク結果で更新
- `docs/architecture.md` に新機能（インデックス、JOIN、GROUP BY、式評価等）を反映
- `docs/file_format.md` にインデックスページのフォーマットを追記
- `README.md` の対応SQL構文セクションを更新

#### 完了条件
- `make quality` 全パス
- ドキュメントの内容がコードベースの現状と一致している

---

## タスク依存関係

```
Task 23 (式評価) ────→ Task 26 (GROUP BY) ──→ Task 27 (HAVING)

Task 24 (AS)          ← 独立

Task 25 (DISTINCT)    ← 独立

Task 28 (INDEX基盤) ──→ Task 29 (INDEX書込) ──→ Task 30 (INDEXクエリ最適化)

Task 31 (INNER JOIN) ──→ Task 32 (LEFT JOIN)

Task 33 (IN/BETWEEN)  ← 独立

Task 34 (ベンチマーク) ← 全タスク完了後
```

## 推奨実行順序

1. **Task 23** — 式評価（GROUP BY の前提、基本機能）
2. **Task 24** — AS エイリアス（小規模・独立）
3. **Task 25** — DISTINCT（小規模・独立）
4. **Task 33** — IN / BETWEEN（小規模・独立）
5. **Task 26** — GROUP BY（Task 23 依存）
6. **Task 27** — HAVING（Task 26 依存）
7. **Task 28** — CREATE INDEX 基盤
8. **Task 29** — INDEX 書き込み連動
9. **Task 30** — INDEX クエリ最適化 + ベンチマーク
10. **Task 31** — INNER JOIN
11. **Task 32** — LEFT JOIN
12. **Task 34** — 最終ベンチマーク・ドキュメント更新
