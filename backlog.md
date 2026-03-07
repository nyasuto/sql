# バックログ（次期スプリント）

## 現状分析

Task 0-14 完了。CRUD + ORDER BY + トランザクション/WAL + カタログ永続化が実装済み。

### パフォーマンス現況

| 操作 | 自作 vs SQLite | 状態 |
|------|---------------|------|
| INSERT 1万件 | 1.2倍遅い | 実用レベル |
| キー検索 | 8.2倍速い | SQLiteを上回る |
| フルスキャン | 3.0倍速い | SQLiteを上回る |
| **範囲フィルタ** | **7.0倍遅い** | **最大のボトルネック** |

### 機能ギャップ（本家SQLiteとの差分）

- 範囲クエリがフルスキャン+フィルタ方式（B-Tree範囲走査未使用）
- 集約関数なし（COUNT, SUM, AVG, MIN, MAX）
- LIMIT / OFFSET なし
- NULL 未対応（IsNullフィールドは存在するが未使用）
- DROP TABLE なし
- LIKE 演算子なし
- セカンダリインデックスなし
- JOIN なし

---

## タスク定義

Worker AI は以下のタスクを上から順に1つずつ実行すること。
各タスクは「テスト作成 → 実装 → make quality」のサイクルで完結する。

---

### Task 15: B-Tree 範囲スキャンの実装（SELECT性能の最大ボトルネック解消）

**背景:** 範囲フィルタが本家の7.0倍遅い最大の原因は、`WHERE id > 500 AND id < 600` のようなクエリでも全行をフルスキャンしてからGoコードでフィルタしていること。B-Treeの構造上、開始キーから直接Leafノードを探索し、終了キーに達したら打ち切るべき。

#### Step 1: `ScanRowsInRange` のテスト作成

- `internal/storage/btree_test.go` に以下のテストを追加:
  - 1,000件INSERTした後、`ScanRowsInRange(minKey, maxKey)` で範囲内の行のみ返ることを検証
  - 境界値テスト: min/maxがちょうどセルのキーと一致するケース
  - 範囲内にデータが0件のケース
  - min=0, max=MaxUint32（全件返却）のケース

#### Step 2: `ScanRowsInRange` の実装

- `internal/storage/table.go` に `ScanRowsInRange(minKey, maxKey uint32) ([]*Row, error)` を追加
- `findLeaf(minKey)` でスキャン開始Leafを特定
- Leafノード内でkey >= minKeyのセルからスキャン開始
- key > maxKey に達したらスキャン打ち切り（next-leaf走査も不要）
- Step 1 のテストがパスすることを確認

#### Step 3: VMの `execSelect` への統合

- `internal/vm/vm.go` の `execSelect` に範囲条件の検出ロジックを追加
- WHERE句が `pk > N AND pk < M`、`pk >= N AND pk <= M` 等のプライマリキー範囲条件の場合、`ScanRowsInRange` に切り替え
- `extractPrimaryKeyRange` 関数を新規作成（`extractPrimaryKeyEquals` を参考に）
- 既存の比較テスト・VMテストが全パスすることを確認

#### Step 4: ベンチマーク再計測とレポート更新

- `make benchmark` を実行して範囲フィルタの改善を計測
- `docs/benchmark_report.md` の範囲フィルタセクションを更新

#### 完了条件
- `make quality` 全パス
- 範囲フィルタのベンチマークが改善されている

---

### Task 16: COUNT / MIN / MAX 集約関数の実装

**背景:** `SELECT COUNT(*) FROM table` は最も基本的な集約クエリ。現在のパーサーはSELECTのカラム位置に関数呼び出し構文を認識できない。

#### Step 1: AST・パーサーに関数呼び出しを追加

- `internal/compiler/ast.go` に `FunctionCallExpr` を追加: `{Name string, Args []Expression}`
- `internal/compiler/parser.go` の `parsePrimaryExpression` で `ident(` パターンを検出して `FunctionCallExpr` を生成
- `internal/compiler/parser_test.go` に `SELECT COUNT(*) FROM t` / `SELECT MIN(id) FROM t` のパーステストを追加

#### Step 2: VMに集約処理を追加

- `internal/vm/vm.go` の `execSelect` で `FunctionCallExpr` がカラムリストに含まれる場合を検出
- COUNT(*): 全行スキャン後の行数を返却
- COUNT(col): NULLでない行数（NULL実装後に正確になるが、現状は全行カウント）
- MIN(col) / MAX(col): フルスキャンで最小・最大値を計算
- `internal/vm/vm_test.go` にCOUNT / MIN / MAX のテストを追加

#### Step 3: 本家SQLiteとの比較テスト

- `internal/testutil/compare_test.go` に集約関数の比較テストを追加:
  - `TestCompareCountStar`, `TestCompareMinMax`
  - WHERE条件付きのCOUNTテスト

#### 完了条件
- `make quality` 全パス

---

### Task 17: SUM / AVG 集約関数の追加

**背景:** Task 16 で関数呼び出しの基盤ができていれば、SUM/AVGは追加のパーサー変更なしで実装可能。

#### Step 1: VMに SUM / AVG 処理を追加

- `execSelect` の集約ハンドラに SUM / AVG を追加
- SUM: INTEGER カラムの合計値を計算
- AVG: SUM / COUNT を計算（結果はINTEGER除算、小数点は切り捨て、または文字列フォーマットで対応）
- `internal/vm/vm_test.go` に SUM / AVG のテストを追加

#### Step 2: 本家SQLiteとの比較テスト

- `internal/testutil/compare_test.go` に `TestCompareSumAvg` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 18: LIMIT / OFFSET の実装

**背景:** ページネーション用の基本的なSQL機能。パーサーとVMの変更のみで実装可能。

#### Step 1: パーサーに LIMIT / OFFSET 構文を追加

- `internal/compiler/token.go` に `TokenLimit`, `TokenOffset` を追加
- `internal/compiler/ast.go` の `SelectStatement` に `Limit *int` / `Offset *int` フィールドを追加
- `internal/compiler/parser.go` の `parseSelect` でORDER BYの後に `LIMIT N [OFFSET M]` を解析
- パーサーテストを追加

#### Step 2: VMに LIMIT / OFFSET 処理を追加

- `execSelect` でフィルタ+ソート後の結果に対して OFFSET 分スキップ、LIMIT 分だけ返却
- `internal/vm/vm_test.go` に LIMIT / OFFSET テストを追加

#### Step 3: 本家SQLiteとの比較テスト

- `internal/testutil/compare_test.go` に `TestCompareLimitOffset` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 19: NULL リテラルと IS NULL / IS NOT NULL の実装

**背景:** `Value.IsNull` フィールドは既にあるが、パーサーがNULLリテラルを認識せず、IS NULL構文もない。SQLの正確性として不可欠。

#### Step 1: パーサーにNULLサポートを追加

- `internal/compiler/token.go` に `TokenNull`, `TokenIs`, `TokenNot` を追加
- `internal/compiler/ast.go` に `NullLiteral` / `IsNullExpr` / `IsNotNullExpr` を追加
- `parsePrimaryExpression` で `NULL` をリテラルとして認識
- `parseComparison` で `expr IS [NOT] NULL` を解析
- パーサーテストを追加

#### Step 2: VMでのNULL評価

- `evalLiteral` で `NullLiteral` → `Value{IsNull: true}` を返す
- `evalWhere` で `IsNullExpr` / `IsNotNullExpr` を評価
- `compareValues` でNULLを含む比較の処理（NULL = NULL → false、NULLの順序付け）
- `formatValue` でNULL → 空文字列を返す
- VM テストを追加

#### Step 3: INSERT時のNULLデフォルト値

- カラムリスト付きINSERTで省略されたカラムにNULLをデフォルトセット
- 本家SQLiteとの比較テストを追加

#### 完了条件
- `make quality` 全パス

---

### Task 20: DROP TABLE の実装

**背景:** 基本的なDDL操作。テーブルカタログからの除去とカタログ再保存が必要。

#### Step 1: パーサーに DROP TABLE を追加

- `internal/compiler/token.go` に `TokenDrop` を追加
- `internal/compiler/ast.go` に `DropTableStatement` を追加
- `internal/compiler/parser.go` に `parseDropTable` を実装
- パーサーテストを追加

#### Step 2: VMに `execDropTable` を実装

- テーブルカタログ（`vm.tables`）からエントリ削除
- `saveCatalog()` でカタログを更新保存
- （B-Treeページの再利用は実装しない。ページは放置し、カタログから参照を外すのみ）
- VM テストを追加

#### Step 3: 本家SQLiteとの比較テスト

- `internal/testutil/compare_test.go` に `TestCompareDropTable` を追加:
  - テーブル削除後に同名テーブルを再作成できることを検証
  - 削除済みテーブルへのSELECTがエラーになることを検証

#### 完了条件
- `make quality` 全パス

---

### Task 21: LIKE 演算子の実装

**背景:** 文字列のパターンマッチング。`%` は任意の文字列、`_` は任意の1文字にマッチ。

#### Step 1: パーサーに LIKE を追加

- `internal/compiler/token.go` に `TokenLike` を追加
- `parseComparison` で `expr LIKE expr` を `BinaryExpr{Op: TokenLike}` として解析
- パーサーテストを追加

#### Step 2: VMに LIKE 評価を追加

- `evalComparison` で `TokenLike` の場合に `matchLike(text, pattern string) bool` を呼び出す
- `matchLike` はシンプルな再帰またはDP方式で `%` と `_` のワイルドカードマッチングを実装
- VM テストを追加（`%` 前方一致、後方一致、中間一致、`_` 1文字マッチ）

#### Step 3: 本家SQLiteとの比較テスト

- `internal/testutil/compare_test.go` に `TestCompareLike` を追加

#### 完了条件
- `make quality` 全パス

---

### Task 22: ドキュメント更新

- `docs/architecture.md` を現在の実装状態（DELETE/UPDATE/ORDER BY/トランザクション/WAL/カタログ永続化）に合わせて更新
- `docs/file_format.md` にカタログページ（ページ0）とWALファイルのフォーマットを追記
- `README.md` に新しいSQL構文（DELETE, UPDATE, ORDER BY, BEGIN/COMMIT/ROLLBACK）の使用例を追加
- 制約・未実装機能リストを更新

#### 完了条件
- ドキュメントの内容がコードベースの現状と一致している
