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
