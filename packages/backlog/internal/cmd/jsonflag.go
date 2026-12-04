package cmd

import "regexp"

// jsonFieldsPattern は --json の直後に空白区切りで書かれたフィールド指定
// (例: issueKey,summary) とみなすトークンの形式。
var jsonFieldsPattern = regexp.MustCompile(`^[a-z][A-Za-z0-9_]*(,[a-z][A-Za-z0-9_]*)*$`)

// normalizeJSONFlag は `--json issueKey,summary` を `--json=issueKey,summary` に正規化する。
//
// --json は値なしで全フィールドを意味するため NoOptDefVal="*" を持つ。pflag は
// NoOptDefVal 付きフラグの次トークンを値として消費しないので、正規化しないと
// 空白区切りのフィールド指定が位置引数として黙って無視される。
//
// 次トークンが jsonFieldsPattern に一致する場合のみ結合する。それ以外
// (別フラグ、PROJ-123、12345、* など)は位置引数として残す。"--" 以降は書き換えない。
//
// 既知の制約: `repo view --json backend` のように --json の後ろに小文字の識別子の
// 位置引数を書くと、フィールド指定として解釈される。回避策は位置引数を --json の前に書くこと。
//
// 入力スライスは変更せず、新しいスライスを返す。
func normalizeJSONFlag(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if a == "--json" && i+1 < len(args) && jsonFieldsPattern.MatchString(args[i+1]) {
			out = append(out, "--json="+args[i+1])
			i++
			continue
		}
		out = append(out, a)
	}
	return out
}
