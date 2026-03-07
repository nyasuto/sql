# アーキテクチャ

本ドキュメントでは、自作SQLiteクローンエンジン（sqldb）の全体アーキテクチャと各コンポーネントの役割を解説する。

## 全体構成

```
┌─────────────────────────────────────────────┐
│                   REPL                      │
│              (cmd/sqldb/main.go)             │
├─────────────────────────────────────────────┤
│              SQL Compiler                   │
│           (internal/compiler/)              │
│   ┌──────────┐  ┌────────┐  ┌───────────┐  │
│   │  Lexer   │→ │ Parser │→ │    AST    │  │
│   └──────────┘  └────────┘  └───────────┘  │
├─────────────────────────────────────────────┤
│            Virtual Machine (VM)             │
│              (internal/vm/)                 │
│   ┌──────────────────────────────────────┐  │
│   │  CREATE TABLE / INSERT / SELECT 実行  │  │
│   │  WHERE評価 (AND/OR/比較演算子)        │  │
│   └──────────────────────────────────────┘  │
├─────────────────────────────────────────────┤
│           Storage Engine                    │
│            (internal/storage/)              │
│   ┌────────────┐  ┌─────────────────────┐  │
│   │   Pager    │  │   B-Tree (Table)    │  │
│   │ (ページI/O) │  │  Leaf / Internal    │  │
│   └────────────┘  └─────────────────────┘  │
│           ↕ ファイルI/O                      │
│        [database.db]                        │
└─────────────────────────────────────────────┘
```

## データフロー

1. ユーザーがREPLにSQL文を入力
2. **Lexer** が入力文字列をトークン列に変換
3. **Parser** がトークン列をAST（抽象構文木）に変換
4. **VM** がASTを受け取り、Storage Engine経由でデータ操作を実行
5. 結果をREPLが表示

## コンポーネント詳細

### 1. REPL (`cmd/sqldb/main.go`)

アプリケーションのエントリーポイント。対話型プロンプトを提供する。

- **メタコマンド**: `.exit` でプログラムを終了
- **ファイル指定**: コマンドライン引数でデータベースファイルを指定可能。省略時はインメモリ動作
- **出力形式**: カラム名をヘッダとして表示し、各行をパイプ(`|`)区切りで出力

### 2. SQL Compiler (`internal/compiler/`)

SQL文字列をAST（抽象構文木）に変換するフロントエンド。

#### Lexer (`lexer.go`)

入力文字列を1文字ずつ走査し、トークン列を生成する。

- **対応トークン**: SQLキーワード（SELECT, INSERT, CREATE TABLE, WHERE, AND, OR, FROM, INTO, VALUES, PRIMARY KEY）、識別子、整数・文字列リテラル、演算子（`=`, `!=`, `<`, `>`, `<=`, `>=`）、記号（`*`, `,`, `(`, `)`, `;`）
- **大文字小文字非区別**: キーワードは大文字に正規化して判定

#### Parser (`parser.go`)

再帰下降構文解析器。トークン列からASTを構築する。

- **対応SQL文**:
  - `CREATE TABLE name (col1 TYPE, col2 TYPE, ...)`
  - `INSERT INTO name [(cols)] VALUES (vals)`
  - `SELECT cols FROM name [WHERE expr]`
- **WHERE式の優先順位**: OR → AND → 比較演算子の順に評価（再帰下降で自然に実現）

#### AST (`ast.go`)

SQL文の構造を表現するデータ型群。

- `Statement` インターフェース: `CreateTableStatement`, `InsertStatement`, `SelectStatement`
- `Expression` インターフェース: `StarExpr`, `IdentExpr`, `IntegerLiteral`, `StringLiteral`, `BinaryExpr`

### 3. Virtual Machine (`internal/vm/`)

ASTを受け取り、Storage Engineに対して実際のデータ操作を行う実行エンジン。

#### VM (`vm.go`)

- **テーブルカタログ**: `map[string]*storage.Table` でテーブルメタデータを管理
- **ページ割り当て**: `nextPage` カウンタで新規テーブルにルートページを割り当て
- **CREATE TABLE**: スキーマ定義を構築し、B-Treeのルートページを初期化
- **INSERT**: 値をRowに変換し、テーブルのB-Treeに挿入
- **SELECT**: 全行をスキャンし、WHERE条件でフィルタ、カラム射影して結果を返却

#### WHERE評価

- `evalWhere`: AND/ORの短絡評価を実装
- `evalComparison`: 左辺・右辺の値を解決し、型に応じた比較を実行
- `compareValues`: INTEGER同士は数値比較、それ以外は文字列比較

### 4. Storage Engine (`internal/storage/`)

データの永続化とB-Treeによるインデックス構造を提供する。

#### Pager (`pager.go`)

固定長ページ単位のI/O管理層。

- **ページサイズ**: 4096バイト（SQLiteと同一）
- **最大ページ数**: 4096（最大約16MB）
- **インメモリモード**: ファイルなしで動作可能（テスト用）
- **ファイルモード**: OS ファイルに対してページ単位で `ReadAt`/`WriteAt`
- **ページキャッシュ**: 一度読み込んだページはメモリに保持
- **フラッシュ**: `Flush()` で全ダーティページをディスクに書き出し、`fsync` を実行

#### Table (`table.go`)

テーブルの行データ管理とB-Tree操作のファサード。

- **Schema**: テーブル名、カラム定義（名前・型）、プライマリキーインデックス
- **Row/Value**: 行データの表現。INTEGER（int32）とTEXT（可変長文字列）をサポート
- **シリアライズ**: Row → バイト列の変換。INTEGER は4バイト固定、TEXTは2バイト長プレフィックス + データ
- **InsertRow**: B-Treeへの行挿入。Leafが満杯の場合は自動分割
- **ScanRows**: 最左Leafからnext-leafポインタを辿って全行を順序通りに走査
- **FindRowByKey**: B-Tree走査によるO(log n)のキー検索

#### B-Tree (`btree.go`)

データをソート済みのツリー構造で管理する。

- **Leaf Node**: 実際の行データを格納。可変長セル（key + rowSize + rowData）
- **Internal Node**: 子ページへのポインタとセパレータキーを格納。固定長セル（child + key）
- **Leaf分割**: ページが満杯になると、セルを2つのLeafに分割し、親にセパレータキーを挿入
- **ルート分割**: ルートがLeafの場合、新しいInternal Nodeをルートとして作成
- **next-leafポインタ**: Leafノード同士をリンクし、範囲スキャンを効率化

詳細なバイナリレイアウトについては [file_format.md](file_format.md) を参照。

## 制約・未実装機能

- **Internal Node分割**: 未実装。Internal Nodeが満杯になるとエラー（約4万件が実用上限）
- **DELETE / UPDATE**: 未対応
- **ORDER BY / GROUP BY / JOIN**: 未対応
- **セカンダリインデックス**: 未対応（プライマリキーのB-Treeのみ）
- **トランザクション / WAL**: 未実装
- **テーブルカタログの永続化**: テーブル定義はメモリ上のみ（再起動で消失）
