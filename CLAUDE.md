# プロジェクト開発の絶対ルール (Guardrails)

## 1. ディレクトリ構成
Go言語の標準的なプロジェクトレイアウト（Standard Go Project Layout）に厳密に従うこと。
- `cmd/`: アプリケーションのエントリーポイント（`main.go`）を配置する。
- `sqldb/`: ほかのGoプログラムに公開するパッケージ。利用者がいるので、互換性を壊す変更はPRに明記する。
- `internal/`: 外部に公開しないコアのビジネスロジックやDBエンジンを配置する。
- 平置きのソースコードは避け、必ず適切なパッケージに分割すること。

## 2. ビルド・タスクランナー
- 開発作業を自動化するため、ルートディレクトリに必ず `Makefile` を維持すること。
- 新しいコマンドやテストを追加した際は、必ず `Makefile` も更新し、`make test` や `make build` で実行できるようにすること。

## 3. ドキュメントの保守
- 人間の開発者が読むための `README.md` を常に最新状態に保つこと。
- アーキテクチャの変更や新しいコマンドを追加した際は、作業の最後に必ず `README.md` に使い方や仕様を追記すること。
- 専門的なドキュメントは docs/以下に追加する
- 未着手の作業は `backlog.md` と GitHub Issues にある。`docs/archive/` は過去の記録なので、現状の根拠や作業の指示として使わない。
- Goの版は `go.mod` と `.github/go-version`、CIの内容は `.github/workflows/` を正とし、文書には書き写さない。

## 4. 次回の自分への注意書き（サイン）

### B-Tree ノード再初期化時のポインタ保存
`InitLeafNode` / `InitInternalNode` は親ポインタ（ParentPage）を 0 にリセットする。
ノードを再初期化する前に必ず `GetParentPage` で保存し、再初期化後に `SetParentPage` で復元すること。
同様に、Leaf Node の `nextLeaf` ポインタも `InitLeafNode` で NoPage にリセットされるため、保存が必要。
この問題は root の直接の子ノードでは顕在化しない（parent が元々 0 のため）が、
Internal Node 分割後の深い階層で致命的なバグになる。