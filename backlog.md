# バックログ

作業の正本は [GitHub Issues](https://github.com/nyasuto/sql/issues) です。
この文書には、Issue の本文だけでは分からないことを書きます。Issue を閉じたら、対応する行も消してください。

## 進める順

1. 単独でできる小さな機能: 算術式 [#1](https://github.com/nyasuto/sql/issues/1)、`AS` [#2](https://github.com/nyasuto/sql/issues/2)、`DISTINCT` [#3](https://github.com/nyasuto/sql/issues/3)、`IN` / `BETWEEN` [#11](https://github.com/nyasuto/sql/issues/11)
2. 集計: `GROUP BY` [#4](https://github.com/nyasuto/sql/issues/4)（#1 が前提）→ `HAVING` [#5](https://github.com/nyasuto/sql/issues/5)
3. インデックス: [#6](https://github.com/nyasuto/sql/issues/6) → [#7](https://github.com/nyasuto/sql/issues/7) → [#8](https://github.com/nyasuto/sql/issues/8)
4. 結合: [#9](https://github.com/nyasuto/sql/issues/9) → [#10](https://github.com/nyasuto/sql/issues/10)
5. ベンチマークの再計測 [#12](https://github.com/nyasuto/sql/issues/12)

上の順番とは別に、保存まわりの課題として、削除した領域の再利用 [#18](https://github.com/nyasuto/sql/issues/18) と、壊れたファイルの検査 [#19](https://github.com/nyasuto/sql/issues/19) がある。#18 と #6 はどちらもファイル形式を変えるので、続けて進めるなら形式の変更を 1 回にまとめる。

Issue 本文の `Task 23`〜`34` は、#1〜#12 に順に対応します。

## Issue になっていない不具合

- `TEXT` の列の `SUM` と `AVG` は、数字が入っていても 0 になる（SQLite は数字として読めるものを足す）
- `TEXT PRIMARY KEY` は 2 行目から重複エラーになる
- 対話コマンドは、`BEGIN` / `COMMIT` を使わないと終了するまでディスクに書かない。失敗した文も取り消さない（2 行目で失敗した `UPDATE` の 1 行目は変わったまま残る。容量の上限に達した `INSERT` では行が失われることがある）。`cmd/sqldb` が `internal/vm` を直接使っているためで、`sqldb` パッケージを使うようにすれば両方直る
- ほかの利用者も書けるディレクトリにデータベースを置くと、`-wal` の名前でシンボリックリンクを作られたとき、コミットがリンク先を上書きする
