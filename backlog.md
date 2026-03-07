# バックログ

PRD Task 0-6 完了後の次期タスク候補。優先度順に記載。
確認後、採用するタスクを `prd.md` に追加する運用を想定。

---

## 優先度: 高

### Task 7: Internal Node 分割の実装

**目的:** 現在約4万件でINSERTが失敗する上限を撤廃し、スケーラビリティを確保する。

**背景:**
- `insertIntoParent` で Internal Node が満杯になると `"internal node split not yet implemented"` エラーを返している（`table.go:345`, `table.go:360`）
- ベンチマークでも10万件INSERTがSkipされており、本家との正確な比較ができない
- B-Tree実装としての完成度に直結する最重要課題

**実装内容:**
- Internal Node の再帰的分割ロジック追加
- 分割時の子ノードの親ポインタ更新
- 10万件INSERT のベンチマーク有効化と再計測
- 既存の比較テストに大規模データケース追加

---

### Task 8: SELECT の B-Tree 最適化（プライマリキー検索の高速化）

**目的:** WHERE句でプライマリキーを条件指定した場合、フルスキャンではなくB-Tree検索を使うようにする。

**背景:**
- 現在すべてのSELECTが `ScanRows()`（フルスキャン）ベースで、WHERE評価はGoコードで逐次フィルタしている
- `FindRowByKey` は既に実装済みだが、VMから呼ばれていない
- ベンチマークでキー検索が本家の約217倍遅い主因（ただしベンチマーク構造の影響もあり）

**実装内容:**
- VMの `execSelect` でWHERE句を解析し、プライマリキーの等値条件（`id = N`）を検出
- 該当する場合は `FindRowByKey` を使用してO(log n)検索に切替
- ベンチマーク再計測で効果確認

---

## 優先度: 中

### Task 9: DELETE 文の実装

**目的:** CRUD操作の完成（現在CRのみ）。

**実装内容:**
- Lexer/Parser に `DELETE FROM table WHERE ...` の対応追加
- VM に `execDelete` 実装
- B-Tree からのセル削除ロジック（Leaf Node内のセル除去とバイトシフト）
- 本家SQLiteとの出力比較テスト追加

---

### Task 10: UPDATE 文の実装

**目的:** CRUD操作の完成。

**実装内容:**
- Lexer/Parser に `UPDATE table SET col = val WHERE ...` の対応追加
- VM に `execUpdate` 実装
- 行の上書き（削除+再挿入、またはin-place更新）
- 本家SQLiteとの出力比較テスト追加

---

### Task 11: パフォーマンス改善（メモリ・CPU）

**目的:** ベンチマークで特定されたボトルネックを改善し、INSERT性能を向上させる。

**対象:**
1. **セルオフセットテーブル導入**: `leafCellOffset` の線形走査 O(n) を O(1) に改善。各セルの開始位置をLeafヘッダ直後に固定幅で記録
2. **シリアライズバッファの再利用**: `InsertRow` で毎回 `make([]byte, PageSize)` しているのを `sync.Pool` 等で再利用
3. **Leaf分割の効率化**: 全セルをGoスライスにコピーせず、ページ内バイト列の直接 `copy` で分割

---

## 優先度: 低

### Task 12: ORDER BY の実装

**実装内容:**
- Parser に ORDER BY 句の解析追加
- VM でソート処理を実装（プライマリキー順はB-Treeが保証、それ以外はインメモリソート）

### Task 13: テーブルカタログの永続化

**実装内容:**
- テーブル定義（Schema）をページ0等の特別なページに保存
- DB再オープン時にカタログを復元し、既存テーブルへのアクセスを可能にする

### Task 14: トランザクション / WAL の実装

**実装内容:**
- BEGIN / COMMIT / ROLLBACK の対応
- Write-Ahead Logging による障害復旧の基盤構築
