# sqldb - SQLite互換データベースエンジン

Go言語でゼロから構築するSQLiteライクなデータベースエンジン。本家SQLiteとの出力正確性・パフォーマンス比較を行う。

## ディレクトリ構成

```
cmd/sqldb/     - アプリケーションのエントリーポイント
sqldb/         - ほかの Go プログラムから使う公開パッケージ
internal/
  compiler/    - SQL字句・構文解析（パーサー）
  storage/     - ページング（ストレージエンジン）
  vm/          - 仮想マシン（クエリ実行）
  testutil/    - 本家SQLite検証用テストユーティリティ
docs/          - 技術ドキュメント
```

## 必要要件

- Go（版は `go.mod` を参照）
- GCC（テストで使う mattn/go-sqlite3 が cgo に依存。ビルドだけなら不要）
- golangci-lint（静的解析用）

## 使い方

```bash
# ビルド
make build

# インメモリモードで起動
./bin/sqldb

# ファイルを指定して起動（データ永続化）
./bin/sqldb mydb.db

# テスト実行
make test

# 強制終了やデータ消失の再現テストだけを実行
make test-safety

# 本家SQLiteとの出力比較テスト
make test-compare

# ベンチマーク（自作エンジン vs 本家SQLite 性能比較）
make benchmark

# 品質チェック（テスト + フォーマット + lint）
make quality

# クリーン
make clean
```

## Go プログラムから使う

```bash
go get github.com/nyasuto/sql/sqldb
```

```go
db, err := sqldb.Open("library.db") // sqldb.Memory ならメモリ上だけ
if err != nil {
	return err
}
defer db.Close()

// 値は ? で渡す。SQL の文字列には混ざらないので、' を含む値も安全に扱える
_, err = db.Exec("INSERT INTO loans VALUES (?, ?, ?)", id, book, "O'Brien")

rows, err := db.Query("SELECT title FROM books WHERE id = ?", id)
if err != nil {
	return err
}
for rows.Next() {
	var title *string // NULL は nil、空文字は "" になる
	if err := rows.Scan(&title); err != nil {
		return err
	}
}

tx, err := db.Begin()
if err != nil {
	return err
}
defer tx.Rollback() // Commit のあとなら何もしない
result, err := tx.Exec("UPDATE books SET borrower = ? WHERE id = ? AND borrower IS NULL", who, book)
if err != nil {
	return err
}
if result.RowsAffected == 0 {
	return errors.New("すでに貸出中")
}
return tx.Commit()
```

- **保存**: `Exec` と `Commit` は、ディスクに書き終えてから成功を返す。途中で落ちたら、次の `Open` がその文やトランザクションの前の状態に戻す。
- **並行利用**: 複数の goroutine から同時に使える。処理は 1 つずつ進み、トランザクションの間はほかの処理が待つ。`tx` を開いている goroutine から `db.Exec` や `db.Query` を呼ぶと止まってしまうので、`tx` のほうを使う。
- **1 ファイル 1 プロセス**: 同じファイルを 2 つの `DB` や 2 つのプロセスで同時に開くことはできない。2 つ目の `Open` は `ErrLocked` を返す（対話コマンドで開いている間も同じ）。Windows と、ロックのないネットワークファイルシステムでは検査できず、同時に開くとファイルが壊れる。
- **別の形式のファイル**: `Open` は `ErrNotDatabase` を返し、ファイルを変更しない。
- **バックアップ**: データベースを閉じてからコピーする。戻すときは、隣に `-wal` で終わるファイルが残っていれば先に消す（残したまま開くと、戻したデータが壊れることがある）。
- **トランザクション中の失敗**: `tx.Exec` が失敗したら、その `tx` は取り消すしかない。`Commit` を呼んでも、取り消して `ErrTxFailed` を返す。
- **主キーの重複**: `Exec` は `ErrDuplicateKey` を返す（`errors.Is` で調べる）。
- **型**: 渡せるのは整数、文字列、bool（1 と 0 で保存）、nil、`driver.Valuer`。NULL は `sql.NullString`、`*string` へのポインタ、`*any` で受け取る。
- cgo は不要（GCC がいるのは、このリポジトリのテストだけ）。

`database/sql` からも使える。

```go
import (
	"database/sql"

	_ "github.com/nyasuto/sql/sqldb"
)

db, err := sql.Open("sqldb", "library.db")
result, err := db.Exec("UPDATE books SET borrower = ? WHERE id = ? AND borrower IS NULL", who, book)
n, err := result.RowsAffected() // 0 なら、すでに貸出中
```

## 対応SQL構文

### DDL（データ定義）

```sql
-- テーブル作成
CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER);

-- テーブル削除
DROP TABLE users;
```

### DML（データ操作）

```sql
-- データ挿入
INSERT INTO users VALUES (1, 'Alice', 30);

-- カラムリスト付きINSERT（省略カラムはNULL）
INSERT INTO users (id, name) VALUES (2, 'Bob');

-- 文字列の中の ' は '' と書く
INSERT INTO users VALUES (4, 'O''Brien', 40);

-- NULLリテラル
INSERT INTO users VALUES (3, NULL, 25);

-- 全件取得
SELECT * FROM users;

-- カラム指定
SELECT name, age FROM users;

-- WHERE条件（比較演算子、AND、OR）
SELECT * FROM users WHERE age >= 20 AND age < 30;

-- INTEGER の列は、文字列と比べても数値として比べる（SQLite と同じ）
SELECT * FROM users WHERE age >= '20';

-- IS NULL / IS NOT NULL
SELECT * FROM users WHERE name IS NOT NULL;

-- LIKE / NOT LIKE（% = 0文字以上、_ = 任意の1文字）
SELECT * FROM users WHERE name LIKE 'A%';
SELECT * FROM users WHERE name NOT LIKE '%test%';

-- 集約関数（NULLの行を数えるのは COUNT(*) だけ。値が1つもなければ COUNT は 0、ほかは NULL）
SELECT COUNT(*), COUNT(name) FROM users;
SELECT MIN(age), MAX(age), SUM(age), AVG(age) FROM users;

-- ORDER BY（ASC/DESC）
SELECT * FROM users ORDER BY age DESC;
SELECT * FROM users ORDER BY name ASC, age DESC;

-- LIMIT / OFFSET
SELECT * FROM users LIMIT 10;
SELECT * FROM users LIMIT 10 OFFSET 20;

-- UPDATE
UPDATE users SET age = 31 WHERE name = 'Alice';
UPDATE users SET name = 'Charlie', age = 28 WHERE id = 3;

-- DELETE
DELETE FROM users WHERE age < 20;
DELETE FROM users;
```

### TCL（トランザクション制御）

```sql
BEGIN TRANSACTION;
INSERT INTO users VALUES (10, 'Test', 20);
COMMIT;

BEGIN;
DELETE FROM users WHERE id = 10;
ROLLBACK;  -- DELETE が取り消される
```

## 主な機能

- **B-Tree**: プライマリキーによるソート済みデータ格納。Leaf/Internal Node の自動分割
- **プライマリキー最適化**: PK等値検索（O(log n)）、PK範囲スキャン
- **カタログ永続化**: テーブル定義をページ0に保存。DB再オープン時に自動復元
- **WAL**: Write-Ahead Loggingによるクラッシュリカバリ
- **プレースホルダ**: `?` に値を渡せる（公開パッケージのみ。`LIMIT ?` と `OFFSET ?` も可）
- **NULL対応**: NULLリテラル、IS NULL / IS NOT NULL、SQL標準のNULL比較セマンティクス
- **パフォーマンス最適化**: セルオフセットテーブル、sync.Poolバッファ再利用、Leaf分割の効率化

## 制約・未実装機能

- データベースは最大約16MB、1行は約4KBまで。削除した領域は再利用しないので、追加と削除を繰り返すと、残っている行が少なくても上限に達する
- テーブルの定義は全部で約4KBまで（列が2つの表で100個ほど）
- INTEGER は32ビット（範囲外はエラー）。負の数は `?` か `'-5'` で渡す（`-5` とは書けない）
- `GROUP`、`INDEX`、`JOIN`、`IN` など、これから対応する構文の語は、新しいテーブルと列の名前に使えない。前の版で作ったテーブルにあれば今は使えるが、その構文に対応した版からは読めなくなるので、早めに別の名前のテーブルへ移す
- プライマリキーに使えるのは INTEGER だけ。NULL は入れられず、省略しても番号は振らない
- JOIN（単一テーブルのクエリのみ対応）
- GROUP BY / HAVING
- サブクエリ
- セカンダリインデックス（プライマリキーのB-Treeのみ）
- ALTER TABLE
- 外部キー制約
- UNIQUE制約（プライマリキー以外）
- 浮動小数点型（INTEGER と TEXT のみ対応）
- ネストトランザクション / SAVEPOINT

## ドキュメント

- [アーキテクチャ](docs/architecture.md) - 全体設計と各コンポーネントの解説
- [ファイルフォーマット](docs/file_format.md) - ページ構造、B-Tree、カタログ、WALのバイナリ仕様
- [ベンチマークレポート](docs/benchmark_report.md) - 本家SQLiteとの性能比較結果
