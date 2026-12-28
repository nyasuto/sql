# アーキテクチャ

本ドキュメントでは、自作SQLiteクローンエンジン（sqldb）の全体アーキテクチャと各コンポーネントの役割を解説する。

## 全体構成

```
┌──────────────────────┬──────────────────────┐
│         REPL         │    公開パッケージ    │
│ (cmd/sqldb/main.go)  │       (sqldb/)       │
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
│   │  DML: SELECT / INSERT / UPDATE /     │  │
│   │       DELETE                         │  │
│   │  DDL: CREATE TABLE / DROP TABLE      │  │
│   │  TCL: BEGIN / COMMIT / ROLLBACK      │  │
│   │  WHERE評価 / ORDER BY / LIMIT        │  │
│   │  集約関数 (COUNT/MIN/MAX/SUM/AVG)    │  │
│   └──────────────────────────────────────┘  │
├─────────────────────────────────────────────┤
│           Storage Engine                    │
│            (internal/storage/)              │
│   ┌────────────┐  ┌─────────────────────┐  │
│   │   Pager    │  │   B-Tree (Table)    │  │
│   │ (ページI/O) │  │  Leaf / Internal    │  │
│   └────────────┘  └─────────────────────┘  │
│   ┌────────────┐  ┌─────────────────────┐  │
│   │  Catalog   │  │       WAL           │  │
│   │ (ページ0)   │  │ (障害復旧ログ)       │  │
│   └────────────┘  └─────────────────────┘  │
│           ↕ ファイルI/O                      │
│      [database.db]  [database.db-wal]       │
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

### 公開パッケージ (`sqldb/`)

ほかのGoプログラムに組み込むための入り口。使い方は README を参照。

- **DB** (`sqldb.go`): `Open` / `Close` / `Exec` / `Query` / `Begin`。実行の順番を表すトークンを1つだけ持ち、文またはトランザクションが終わるまで占有する。トランザクション外の `Exec` も内部でトランザクションにするので、失敗すれば何も残らず、成功すればディスクに届いている
- **Tx** (`tx.go`): `Exec` が失敗すると、文が途中まで適用されている可能性があるため、以後の `Exec` と `Query` は `ErrTxFailed` になる。`Commit` も `Rollback` も変更を取り消してトランザクションを終える
- **Rows** (`rows.go`): 結果をすべてメモリに持つ。NULLと空文字を区別する
- **引数** (`args.go`): Goの値をリテラルのASTノードに変換し、パーサーが `?` の位置に置く。値はSQL文字列にならない
- **database/sql ドライバー** (`driver.go`): 名前は `sqldb`。1つの `sql.DB` の全接続が1つの `DB` を共有する

### 2. SQL Compiler (`internal/compiler/`)

SQL文字列をAST（抽象構文木）に変換するフロントエンド。

#### Lexer (`lexer.go`)

入力文字列を1文字ずつ走査し、トークン列を生成する。

- **対応トークン**: SQLキーワード（SELECT, INSERT, UPDATE, DELETE, CREATE TABLE, DROP TABLE, BEGIN, COMMIT, ROLLBACK, WHERE, AND, OR, FROM, INTO, VALUES, SET, ORDER BY, ASC, DESC, LIMIT, OFFSET, IS, NOT, NULL, LIKE, PRIMARY KEY）、識別子、整数・文字列リテラル、演算子（`=`, `!=`, `<`, `>`, `<=`, `>=`）、記号（`*`, `,`, `(`, `)`, `;`）、プレースホルダ（`?`）
- **文字列**: `''` を `'` と読む。閉じる `'` がなければエラー
- **コメント**: `--` から行末まで
- **大文字小文字非区別**: キーワードは大文字に正規化して判定

#### Parser (`parser.go`)

再帰下降構文解析器。トークン列からASTを構築する。1回に1文だけを受け付け、文の後ろに余分な語があればエラーにする。

- **対応SQL文**:
  - `CREATE TABLE name (col1 TYPE, col2 TYPE, ...)`
  - `DROP TABLE name`
  - `INSERT INTO name [(cols)] VALUES (vals)`
  - `SELECT cols FROM name [WHERE expr] [ORDER BY col [ASC|DESC], ...] [LIMIT n] [OFFSET n]`
  - `UPDATE name SET col = val [, ...] [WHERE expr]`
  - `DELETE FROM name [WHERE expr]`
  - `BEGIN [TRANSACTION]` / `COMMIT [TRANSACTION]` / `ROLLBACK [TRANSACTION]`
- **WHERE式**: OR → AND → 比較演算子 → IS [NOT] NULL / LIKE / NOT LIKE の優先順位（再帰下降で実現）
- **集約関数**: `COUNT(*)`, `COUNT(col)`, `MIN(col)`, `MAX(col)`, `SUM(col)`, `AVG(col)` をSELECTカラムとして使用可能
- **NULL**: `NULL` リテラル、`IS NULL` / `IS NOT NULL` 条件
- **LIKE**: `expr LIKE pattern` / `expr NOT LIKE pattern`（`%`, `_` ワイルドカード）

#### AST (`ast.go`)

SQL文の構造を表現するデータ型群。

- `Statement` インターフェース: `CreateTableStatement`, `DropTableStatement`, `InsertStatement`, `SelectStatement`, `UpdateStatement`, `DeleteStatement`, `BeginStatement`, `CommitStatement`, `RollbackStatement`
- `Expression` インターフェース: `StarExpr`, `IdentExpr`, `IntegerLiteral`, `StringLiteral`, `NullLiteral`, `BinaryExpr`, `FunctionCallExpr`, `IsNullExpr`, `IsNotNullExpr`, `LikeExpr`

### 3. Virtual Machine (`internal/vm/`)

ASTを受け取り、Storage Engineに対して実際のデータ操作を行う実行エンジン。

#### VM (`vm.go`)

- **テーブルカタログ**: `map[string]*storage.Table` でテーブルメタデータを管理。ページ0に永続化
- **ページ割り当て**: 新しいページは `Pager.AllocatePage` だけから取る。ほかの方法でページ番号を決めると、別のテーブルのページを上書きする
- **行の選択**: WHERE を持つ文（SELECT、集約、UPDATE、DELETE）は、すべて `matchRows` で対象の行を選ぶ。インデックスなどの絞り込みはここに足す。絞り込みは読む行を減らすだけで、WHERE は必ず評価し直す
  - **PK最適化**: `WHERE id = N` や `WHERE id >= A AND id <= B` は `ScanRowsInRange` で必要な範囲だけを読む。負のキーはフルスキャンになる
- **CREATE TABLE**: スキーマ定義を構築し、B-Treeのルートページを初期化。カタログに永続化
- **DROP TABLE**: テーブルカタログから除去し、カタログをページ0に再保存
- **INSERT**: 値をRowに変換し、テーブルのB-Treeに挿入。カラムリスト付きINSERTで省略カラムにはNULLをセット
- **SELECT**: B-Tree走査で行を取得し、WHERE条件でフィルタ、ORDER BYソート、LIMIT/OFFSETを適用し、カラム射影して結果を返却
  - **集約クエリ**: SELECT句に集約関数を検出した場合、専用の集約パスで実行（`resolveAggregate` で引数を確かめてから、行を計算する）。NULLは先に除き、`COUNT(*)` だけが全行を数える
- **UPDATE**: 削除+再挿入方式。WHERE条件で対象行を特定し、SET句の値を適用
- **DELETE**: 対象行のキーを1つずつB-Treeから削除
- **トランザクション**: `BEGIN` / `COMMIT` / `ROLLBACK` によるトランザクション制御。WALによるクラッシュリカバリ

#### WHERE評価

- `evalWhere`: AND/ORの短絡評価を実装
- `evalComparison`: 左辺・右辺の値を解決し、型に応じた比較を実行。NULL含む比較は常にfalse（SQL標準準拠）
- `compareOperands`（`operand.go`）: SQLiteと同じく、列の型に相手の値を合わせてから比べる。INTEGERの列なら `'10'` も数値として、TEXTの列なら `10` も文字列として扱う
- `compareValues`: ORDER BY、MIN、MAX用に、同じ列の2つの値を比べる。NULLは最小値として扱う
- `IS NULL` / `IS NOT NULL`: NULLの判定
- `LIKE` / `NOT LIKE`: `%`（0文字以上）/ `_`（1文字）ワイルドカードによるパターンマッチ（ASCII の英字だけ、大文字と小文字を区別しない）

### 4. Storage Engine (`internal/storage/`)

データの永続化とB-Treeによるインデックス構造を提供する。

#### Pager (`pager.go`)

固定長ページ単位のI/O管理層。

- **ページサイズ**: 4096バイト（SQLiteと同一）
- **最大ページ数**: 4096（最大約16MB）
- **インメモリモード**: ファイルなしで動作可能（テスト用）
- **ファイルモード**: OS ファイルに対してページ単位で `ReadAt`/`WriteAt`
- **ページキャッシュ**: 一度読み込んだページはメモリに保持
- **ページの追加**: `AllocatePage()` だけが新しいページを作る。`GetPage()` は存在しないページをエラーにする
- **書き出し**: ディスクへの書き込みは `flush()` の1か所だけで、`CommitTransaction()` も `Close()` もここを通る。変更のあるページをWALで守りながら書き、全部書けるか、何も変わらないかのどちらかになる
- **ロック**: 開いている間はファイルをロックし、2つ目の `OpenPager` は `ErrLocked` になる（Windowsを除く）
- **トランザクション**: `BeginTransaction()` / `CommitTransaction()` / `RollbackTransaction()` でWALベースのトランザクション制御

#### Catalog (`catalog.go`)

テーブル定義の永続化を担う。ページ0をカタログページとして使用。

- **シリアライズ**: テーブル名、カラム定義、ルートページ番号、NextRowIDをバイナリ形式でページ0に保存
- **デシリアライズ**: DB再オープン時にページ0からテーブル定義を復元
- **マジックナンバー**: `0x53514C43`（"SQLC"）で有効なカタログを識別。違うファイルは `ErrNotDatabase` で開かない

#### WAL (`wal.go`)

Write-Ahead Loggingによる障害復旧基盤。

- **UNDO ログ方式**: コミット時に、これから書き換えるページの変更前の内容（before-image）をWALファイルに保存。それまでデータベースファイルには何も書かない
- **コミットの順序**: WALを保存して同期 → 変更ページを書いて同期 → コミットマーカーを書いて同期 → WALを削除
- **コミットマーカー**: `0x434F4D54`（"COMT"）でトランザクションの完了を記録
- **書き込みの失敗**: データベースファイルを書いている途中で失敗したらWALを残し、開き直すまでそのPagerを使えなくする
- **クラッシュリカバリ**: DB再オープン時にコミットマーカーなしのWALを検出した場合、before-imageからデータファイルを復元し、元のページ数まで切り詰める
- **テスト**: ファイル操作は `fileSystem` インターフェース（`file.go`）を通す。テストは `crashFS`（`crashfs_test.go`）に差し替え、すべての書き込みと同期の途中で止めて、強制終了と電源断のあとの状態を確かめる
- **WALファイル名**: `database.db-wal`（データベースファイル名 + `-wal`）

#### Table (`table.go`)

テーブルの行データ管理とB-Tree操作のファサード。

- **Schema**: テーブル名、カラム定義（名前・型）、プライマリキーインデックス
- **Row/Value**: 行データの表現。INTEGER（int32）、TEXT（可変長文字列）、NULLをサポート
- **シリアライズ**: Row → バイト列の変換。各カラムにNULLフラグバイト（1バイト）を付与。INTEGER は4バイト固定、TEXTは2バイト長プレフィックス + データ
- **InsertRow**: B-Treeへの行挿入。Leafが満杯の場合は、両方のページに収まる位置で自動分割。`sync.Pool` によるバッファ再利用
- **ScanRows**: 最左Leafからnext-leafポインタを辿って全行を順序通りに走査
- **ScanRowsInRange**: 指定キー範囲内の行のみを効率的にスキャン
- **FindRowByKey**: B-Tree走査によるO(log n)のキー検索
- **DeleteRowByKey**: B-Tree走査による特定キーの行削除

#### B-Tree (`btree.go`)

データをソート済みのツリー構造で管理する。

- **Leaf Node**: 実際の行データを格納。可変長セル（key + rowSize + rowData）
- **Internal Node**: 子ページへのポインタとセパレータキーを格納。固定長セル（child + key）
- **Leaf分割**: ページが満杯になると、セルを2つのLeafに分割し、親にセパレータキーを挿入。`sync.Pool` によるバッファ再利用で高効率化
- **Internal Node分割**: Internal Nodeが満杯になった場合も再帰的に分割。10万件以上のデータに対応
- **ルート分割**: ルートがLeafまたはInternal Nodeの場合、新しいInternal Nodeをルートとして作成
- **next-leafポインタ**: Leafノード同士をリンクし、範囲スキャンを効率化
- **セルオフセットテーブル**: 全セルのバイトオフセットを1パスO(n)で計算し、セル操作を高速化

詳細なバイナリレイアウトについては [file_format.md](file_format.md) を参照。

## 制約・未実装機能

- **JOIN**: 未対応（単一テーブルのクエリのみ）
- **GROUP BY / HAVING**: 未対応
- **サブクエリ**: 未対応
- **セカンダリインデックス**: 未対応（プライマリキーのB-Treeのみ）
- **ALTER TABLE**: 未対応
- **外部キー制約**: 未対応
- **UNIQUE制約**: プライマリキー以外は未対応
- **浮動小数点型**: 未対応（INTEGER と TEXT のみ）
- **ネストトランザクション / SAVEPOINT**: 未対応
