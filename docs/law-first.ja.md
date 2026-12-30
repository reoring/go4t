# 法則から Go へ

[English](law-first.md)

**AI にコードを頼む前に、守るべきルールを書いてもらいます。** たとえば、こんな依頼です。

> リリースの公開条件を法則で書いてください。準備ができていて、許可が取り消されておらず、
> 確認も済んでいることが条件です。必ず公開を許可する条件も明記してください。
> 関数の本体は `go4t synth` に任せます。

入力が何を表し、どんな答えを許すかを人がレビューします。
コンパイラは AI モデルや外部サービスを使わずに判定関数を導きます。
一つに決まる必要があるのは、コードの書き方ではなく、入力ごとの答えです。
生成した関数が元の法則を守ることは、通常の証明器が検査します。
ただし、要件自体が間違っていても、答えが一つに決まれば通ることがあります。
たとえば、許可の取り消しを**入力に含めなければ**、コンパイラはその条件を問い直せません。

## 仕様の不足と矛盾を見つける

[README の `rules.gt`](../README.ja.md#法則から始める) を、法則が 4 本そろった状態で使います。
`v0.13.1` をチェックアウトしたリポジトリのルートで実行してください。
最初の例は Go 1.22 以上で試せます。元のファイルを残して、一時ディレクトリで法則を変更します。

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
sed '/^law publishWhenReady/d' rules.gt > "$work/incomplete.gt"
"$work/go4t" synth "$work/incomplete.gt"
```

終了コードは非ゼロで、`UNDERSPECIFIED` が表示されます。
公開を禁止する 3 本の法則は、それぞれ 4 通りの入力に適用されます。
重複を除くと、答えが決まるのは 8 通りのうち 7 通りです。
`canPublish(true, false, true)` だけは `false` でも `true` でも法則を守れます。

今度は、許可を取り消した後でも公開するように指定します。

```sh
cp rules.gt "$work/conflict.gt"
printf '\nlaw forcePublish() { canPublish(true, true, true) == true }\n' >> "$work/conflict.gt"
"$work/go4t" synth "$work/conflict.gt"
```

こちらは `CONFLICT` で、やはり終了コードは非ゼロです。
同じ入力に対して `revoked` は `false`、`forcePublish` は `true` を要求しています。
法則を並べ替えても矛盾は解消しません。`UNKNOWN` や `UNSUPPORTED` は矛盾が見つかったという意味ではありません。
生成に失敗しても以前の出力が残るので、後続の処理を止めてください。

## Go から判定関数を呼ぶ

元の入力に戻ります。生成したパッケージがルートの Go モジュールからランタイムを読み込めるように、
**リポジトリ内**に新しいディレクトリを作ります。

```sh
out=$(mktemp -d ./publish-demo-XXXXXX)
"$work/go4t" synth rules.gt -o "$out/publish.gt"
"$work/go4t" check "$out/publish.gt"
"$work/go4t" build --emit-go "$out" --package publish "$out/publish.gt"
cat > "$out/publish_test.go" <<'GO'
package publish

import "testing"

func TestPublication(t *testing.T) {
    for bits := 0; bits < 8; bits++ {
        got := CanPublish(bits&4 != 0, bits&2 != 0, bits&1 != 0)
        if got != (bits == 0b101) {
            t.Errorf("%03b: got %v", bits, got)
        }
    }
}
GO
go test "$out"
```

`publish.gt` に判定関数と証明が、`go4t_export.go` に Go の公開 API が入っています。
テストでは、`101` のときだけ公開を許可するという期待値を、生成した実装とは別に用意しています。
`build` だけでは法則を検証しません。証明の対象は判定結果です。
その後、別のプロセスが実際にリリースを公開したかどうかまでは分かりません。
[合成できる型と上限](cli.md#synthesize-a-decision)も参照してください。

## 答えを決めずに要件を検査する

前の例では Go のテストで別の観点から答えを確かめました。
**まだ Go の実装がない段階**でも、独立した要件を書けます。
[アクセス判定の例](../cmd/go4t/testdata/access/policy.gt)の要件は、許可の取り消し・障害・対象の入れ替わりがなく、
準備ができていれば必ず公開することです。判定規則に何と書かれていても、`canPublish` がこの要件を検査します。

この節だけでもリポジトリのルートから試せます。

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
policy=cmd/go4t/testdata/access/policy.gt
"$work/go4t" synth "$policy" --plan auto -o "$work/access.gt" &&
"$work/go4t" check "$work/access.gt"
```

標準エラーに出た JSON の `plan.cut` を見てください。`revoked`、`fault`、`replaced` をまとめて先に判定し、
後段はその結果と `ready`、`connected` を使います。`logged` は規則に登場しません。
`retry` は適用される規則を変えますが、答えは変えません。どちらも入力型には残ります。
判定表が 8 行ずつの二つになっても、元の 128 通りすべてで一致を確認します（`plan.validated`）。

では、なぜ `canPublish` の前提を満たす入力は **8 通り**なのでしょうか。
四つの条件を固定しても `connected`、`retry`、`logged` は自由です。
その 8 通りのどれでも公開できなければなりません。一時コピーの 1 行だけを変え、矛盾のない間違いを作ります。

```sh
sed '/publish: o.ready/s/=> Publish/=> Wait/' "$policy" > "$work/wrong.gt"
"$work/go4t" synth "$work/wrong.gt" --plan auto -o "$work/rejected.gt"
```

終了コードは非ゼロです。`obligations` の `canPublish` に `status: COUNTEREXAMPLE`、
`expected: Publish`、`actual: Wait` が出ます。`ready` だけが真の入力で、すでに要件違反です。
`rejected.gt` は作られず、先ほどの `access.gt` は成功時の内容のまま残ります。

一方、`publish` 行を**削除**すると `UNDERSPECIFIED` になります。`invariant` は答えを補いません。
規則と要件に同じ思い違いがあれば、両方とも通り得ます。規則を写すのではなく、元の要件から独立して確認してください。
[CLI のオプションと制限](cli.ja.md#判定を自動分割し独立した法則を検査する)

## 法則の間違いを見つける

終了したブランチを再開するのは、新しいリビジョンが届いたときだけとします。
[元の Go 関数](../cmd/go4t/testdata/retirement/decision.go)は `func decide(s snapshot) plan`。
非公開の型を変換するコードは不要です。比較時にはパッケージの初期化処理も実行されるため、
**信頼できるコードだけ**を対象にしてください。リポジトリのルートから実行します。

```sh
work=$(mktemp -d)
go build -o "$work/go4t" ./cmd/go4t
fixture=cmd/go4t/testdata/retirement
"$work/go4t" synth "$fixture/retirement.gt" --against "$fixture" \
  --func decide --domain "$fixture/domain.json" --emit-go "$work/review"
```

[前段](../cmd/go4t/testdata/retirement/eligibility.gt)がブランチを維持するか判定し、
[後段](../cmd/go4t/testdata/retirement/retirement.gt)がその結果と現在の状態から操作を選びます。
`rules` の中の `when` は、内側の各法則に前提を加えます。
維持対象のブランチが存在せず、終了記録が残っているとき、次の 2 行がリビジョンの違いを判定します。

```text
identicalHead: o.hasHead && o.sameHead => Retired
newActivity: o.hasHead && !o.sameHead => Rearm
```

`$work` の下にある `review/candidate.go` と `review/evidence.json` を見てください。
各段の判定はそれぞれ 4 通りと 512 通りの全入力で検査します。
それとは別に、元の Go と候補に 7 個のフラグ、前回と今回のリビジョン各 3 種を組み合わせた
1,152 通りの入力を渡します。`EXHAUSTIVE` はこの範囲での一致で、任意の文字列に対する証明ではありません。

次に、一時コピーの `identicalHead` だけを書き換えます。元の Go は変更しません。

```sh
cp "$fixture/eligibility.gt" "$work/"
sed '/identicalHead:/s/=> Retired/=> Rearm/' "$fixture/retirement.gt" > "$work/wrong.gt"
"$work/go4t" synth "$work/wrong.gt" --against "$fixture" \
  --func decide --domain "$fixture/domain.json" --emit-go "$work/rejected"
```

今度は `COUNTEREXAMPLE` が表示され、終了コードは 0 以外になります。
変更後も法則から答えは一つに決まり、証明は通ります。しかし、同じ空でないリビジョンを渡すと、
元の Go は終了状態を保ち、候補は再開します。`rejected` ディレクトリは作られず、先ほどの `review` は残ります。
自分のコードに使うときは[型の対応と比較の条件](cli.ja.md#既存の-go-型を使って合成する)も確認してください。

## Controller に使う 4 本の法則

**依存先が両方とも使えないとき、どちらを待っていると報告しますか。**
[WebApplication の例](../controller/example/policies/web/policy.gt)では、Secret がなくても `needDatabase` が適用されます。
一方、`needSecret` の前提は Database が準備済みであることです。
この前提を外せば、両方が未準備のときに矛盾します。
両方が準備済みでも `Pause` を返す指定には矛盾がありませんが、共通の法則 `webCanProgress` に反します。

| 担当 | 役割 |
| --- | --- |
| アプリケーション | [Go の型](../controller/example/api/web.go)とフィールドを指定し、4 本の法則を書く。Manager への登録と権限設定も担当する。 |
| `go4t controller` | `intent` を合成し、[共通の判断関数](../internal/recipe/web_plan.gtinc)と一緒に検証する。`policy.gt`、Go の公開 API、型付きの Reconciler を生成する。 |
| [Go ライブラリ](../controller/webapp) | 依存先を監視し、オブジェクトの UID とバージョンを読む。1 回の処理で書き込むのは最大 1 件。 |

この例には [controller モジュールが指定する Go](../controller/go.mod)（1.26.9 以上）と Kubernetes 関連の依存パッケージが必要です。
次のコマンドにはクラスタは要りません。リポジトリのルートで実行してください。サブシェルを使うので、実行後も元のディレクトリに戻ります。

```sh
(
  set -e
  cd controller
  go generate ./example ./finalizer
  go run github.com/reoring/go4t/cmd/go4t check example/web/policy.gt
  go test ./example -run '^TestWeb(Intent|Decide|DecisionProduct)$'
  go run github.com/reoring/go4t/cmd/go4t test example/model
  for model in example/model finalizer/model workflow/workflow.gt; do
    go run github.com/reoring/go4t/cmd/go4t check "$model"
    go run github.com/reoring/go4t/cmd/go4t explore "$model" --invariant safe
  done
)
```

アプリごとに `Reconcile` や証明手順を書く必要はありません。
一方、ジェネレーターが CRD や後始末の手順を推測したり、RBAC の権限を追加したりすることもありません。
[アプリ側の設定と権限](cli.md#generate-a-controller)を確認してください。

## 検証できたこと

[検証した実装](https://github.com/reoring/go4t/commit/96b67d62e2)での結果です。
入力の組み合わせと、イベントを順に適用して到達した状態は、別々に数えています。

| 検査 | 結果 | 範囲 |
| --- | ---: | --- |
| [WebApplication の意図](../controller/example/web_policy_test.go) | 8 入力 | 3 つの真偽値の全組み合わせ。 |
| [生成された Go の判断関数](../controller/example/web_contract_test.go) | 172,800 入力 | 真偽値 5 個、各 5 通りの依存先 2 個、各 6 通りの子の観測 3 個。整合しない観測も含む。 |
| [WebApplication モデル](../controller/example/model) | 33,022 状態 | 古い観測、再起動、応答消失、同名再作成、配信の遅延。 |
| [Finalizer モデル](../controller/finalizer/model) | 748 状態 | 通常処理の前提が失われた後の後始末。 |
| [実行先のモデル](../controller/workflow/workflow.gt) | 3,320 状態 | 世代の交代、許可の撤回、期限切れ、操作の終了。 |

3 つの有限モデルで `safe` の探索結果は `EXHAUSTIVE` でした。
意図的に強すぎる条件や安全策を外した例を 6 件用意し、すべてで反例が見つかりました。
同じイベント列を `safe` に対して再生した結果は `TESTED` です。再生だけでは証明になりません。

たとえば、Database が使えなくなる直前に送った子への書き込みは、その後でも受理され得ます。
子のバージョンを検査しても、別のリソースの変更は止められません。
[外部処理の例](cli.md#external-cleanup-and-replay)では、書き込みを受理する側で世代と期限を検査します。

**Kubernetes の動作は別に検査しました。** [envtest 1.37](../controller/example/web_envtest_test.go) では、
status の更新競合、管理外のフィールドの保持、Secret のメタデータだけの取得、監視イベントによる復旧を確認しました。
依存先が準備済みで変更がないとき、クライアントの読み取りは 6 回、書き込みは 0 回でした。
[Kind 1.36.1](../controller/example/web_kind_test.go) では、設定変更後も Service の IP を維持したまま Pod が入れ替わりました。
先に Database を削除してから親を削除しても、子は Kubernetes の GC で回収されました。
どんな状況でも処理が進むことや、許可の撤回が即座に効くことを示す結果ではありません。

API サーバーを使う試験では、`KUBEBUILDER_ASSETS` に envtest のバイナリがあるディレクトリを指定し、
`(cd controller && go test ./example ./finalizer -run Envtest)` を実行します。
Kind の試験では CRD を設置し、リソースを作成・削除します。専用の kubeconfig を持つ使い捨てクラスタだけで試してください。
ノードに `localhost:5099/library/memcached:1.6.38-alpine` とタグを付けたイメージを読み込み、
`GO4T_KIND_KUBECONFIG` に専用ファイルを指定して `(cd controller && go test ./example -run Kind)` を実行します。
試験後はクラスタを削除してください。環境変数が未設定の試験はスキップされます。
前提条件は [ADR 0039](adr/0039-controller-composition.md) にまとめています。
