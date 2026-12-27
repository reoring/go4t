# CLI リファレンス

[English](cli.md)

| コマンド | 目的 |
| --- | --- |
| `go4t check [--full-types] FILE.gt\|DIR...` | 読み込み・型検査・法則と証明の検証。warning では失敗しない。foreign ABI はここでは検査しない。 |
| `go4t analyze ./...` | Go の各関数を抽出できるか調査。証明ではない。 |
| `go4t check ./...` | `//go4t:verify` の付いた Go 関数を抽出し、各パッケージの法則を検査。[例](../examples/direct-go/check.gt) |
| `go4t verify --base REV [--head REV]` | 変更した Go 関数を版間で比較。`--head` 省略時は作業ツリー。 |
| `go4t explore ./...` | `initial` と `step` を持つモデルを再帰的に探索。 |
| `go4t extract DIR --func NAME [-o FILE.gt]` | 対応する純粋 Go 関数を型検査済みのライブラリに変換。既存ファイルは上書きしない。 |
| `go4t verify --against DIR FILE.gt\|DIR` | 元の Go と生成 Go の返り値を比較。既定は有限領域、`--engine smt` は Z3 で Bool と int64 を検証。 |
| `go4t explore FILE.gt\|DIR --invariant NAME` | `initial` から `step` を幅優先で探索し、違反に至る最短のイベント列を表示。 |
| `go4t build [--full-types] [-o FILE] FILE.gt\|DIR...` | 実行ファイルをビルドし、生成した Go ソースを入力の隣に残す。 |
| `go4t build [--full-types] --emit-go DIR [--package NAME] FILE.gt\|DIR...` | Go ソースのみ出力。パッケージ名の既定値は `main`。別名を指定すると型付き export を生成(§8.7)。 |
| `go4t run [--full-types] FILE.gt\|DIR... [-- args...]` | ビルドして実行。stdin を継承、終了コードを保持。 |
| `go4t test FILE.gt\|DIR...` | `Bool` または `IO[Bool]` を返す引数なしの `testName` 関数を実行。 |
| `go4t eval 'EXPR' [FILE.gt\|DIR...]` | 純粋値または IO 結果を評価。import は最初のファイルから。 |
| `go4t bind IMPORT [FILE.gt\|DIR...] [-o FILE.gt\|DIR] [--prefix STR] [--shim DIR]` | 確認用または従来の連携用に宣言と任意の Go shim を生成。 |
| `go4t fmt [-w\|-d\|-l] FILE...\|DIR` | 正規整形。`-l` は差分があれば 1 で終了。 |
| `go4t init <module-path>` / `go4t get <path>@<version>` | プロジェクトと依存の管理。 |
| `go4t lsp` | stdio 言語サーバ(診断、hover、定義、シンボル)。 |

`verify` と `explore` は法則を検査しない。信頼できる純粋なコードだけに使う。
終了コードが 0 なのは `EXHAUSTIVE`（宣言した領域を網羅）か `PROVED`（対応する意味論で差なし）のみ。
実行上限・未対応・反例・単一経路の再生は区別する。[範囲と再現手順](cli.md#checking-a-refactoring)。

証明を検証するのは `check` だけです。`build`、`run`、`test`、`eval` は法則と証明を
生成コードに含めませんが、構文・型検査は行います。

`go4t build` はカレントディレクトリに実行ファイルを作ります。
名前は最初の入力ディレクトリ名、または最初の入力ファイル名から `.gt` を除いたものです。
`-o FILE` で出力先を指定できます。既存のディレクトリは指定できません。
生成した Go ソースは、ディレクトリ入力なら `DIR/_gen`、
ファイル入力なら `FILE_gen` に残ります。
`--emit-go DIR` はソースのみを出力し、`-o` とは併用できません。
`--package NAME` は `--emit-go` を指定したときだけ使えます。
`check` と `main` 以外のパッケージ名で生成するライブラリでは、`main` は省略できます。
定義する場合は `func main() IO[Unit]` とし、ライブラリでは `Main() rt.IO` として公開されます。
`run`、実行ファイルのビルド、パッケージ名を `main` にした `--emit-go` では `main` が必要です。
たとえば、`main` のないライブラリを `run` で実行すると次のエラーになります:
`run: an executable needs func main() IO[Unit]; use build --emit-go DIR --package NAME for a library without main`。

ビルドには PATH 上の Go が必要です。
`go4t` を提供する Go module があれば、それを使います。
なければ、一時 module にコンパイラ内蔵のランタイムを配置します。
ユーザーの `go.mod` は変更しません。
Go のビルド診断は stderr に出力し、失敗時は非ゼロで終了します。

`go4t get <path>@<version>` は `go get` を実行し、選択されたバージョンを
`go4t.mod` に記録します。binding は生成しません。`import "go:<path>"` を使うと、
プログラムの読み込み時に必要な Go パッケージの binding が生成されます。

終了コード:通常の IO エラーは 1、捕捉されない action panic は 2。プログラム内での回復は
`io.tryIO(action) : IO[Result[io.IoError, A]]`。

## ドキュメントのテスト

`go test ./docs ./std` が SPEC、tutorial、stdlib、`docs/laws.md`、英語 README、
`skills/go4t-dev/SKILL.md` のすべての `go4t` fence を取り出し、`go4t check` と同じローダと型検査器にかけます。
`go4t error` fence は拒否されなければなりません。

`selfhost/` は別管理の進行中セルフホストコンパイラで、リリース対象ではありません。
