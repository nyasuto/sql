# sqldb - SQLite互換データベースエンジン

Go言語でゼロから構築するSQLiteライクなデータベースエンジン。本家SQLiteとの出力正確性・パフォーマンス比較を行う。

## ディレクトリ構成

```
cmd/sqldb/     - アプリケーションのエントリーポイント
internal/
  compiler/    - SQL字句・構文解析（パーサー）
  storage/     - ページング（ストレージエンジン）
  vm/          - 仮想マシン（クエリ実行）
  testutil/    - 本家SQLite検証用テストユーティリティ
docs/          - 技術ドキュメント
```

## 必要要件

- Go 1.21+
- GCC（mattn/go-sqlite3のCGO依存）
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

# 本家SQLiteとの出力比較テスト
make test-compare

# ベンチマーク（自作エンジン vs 本家SQLite 性能比較）
make benchmark

# 品質チェック（テスト + フォーマット + lint）
make quality

# クリーン
make clean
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

-- NULLリテラル
INSERT INTO users VALUES (3, NULL, 25);

-- 全件取得
SELECT * FROM users;

-- カラム指定
SELECT name, age FROM users;

-- WHERE条件（比較演算子、AND、OR）
SELECT * FROM users WHERE age >= 20 AND age < 30;

-- IS NULL / IS NOT NULL
SELECT * FROM users WHERE name IS NOT NULL;

-- LIKE / NOT LIKE（% = 0文字以上、_ = 任意の1文字）
SELECT * FROM users WHERE name LIKE 'A%';
SELECT * FROM users WHERE name NOT LIKE '%test%';

-- 集約関数
SELECT COUNT(*) FROM users;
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
- **NULL対応**: NULLリテラル、IS NULL / IS NOT NULL、SQL標準のNULL比較セマンティクス
- **パフォーマンス最適化**: セルオフセットテーブル、sync.Poolバッファ再利用、Leaf分割の効率化

## 制約・未実装機能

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
