package mention

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

var testUsers = []api.User{
	{ID: 101, UserID: "keisuke.miura", Name: "三浦 圭介"},
	{ID: 102, UserID: "yoshinari", Name: "吉成 達也"},
	{ID: 103, UserID: "tanaka", Name: "田中"},
	{ID: 104, UserID: "tanaka2", Name: "田中"},
	{ID: 105, UserID: "hideaki.m", Name: "AI2 Hideaki Matsumoto"},
}

func TestConvert(t *testing.T) {
	tests := []struct {
		name           string
		text           string
		wantOut        string
		wantConverted  []Conversion
		wantUnresolved []string
	}{
		{
			name:          "userId token is converted",
			text:          "@keisuke.miura 確認お願いします",
			wantOut:       "<@U101> 確認お願いします",
			wantConverted: []Conversion{{Token: "keisuke.miura", UserID: 101}},
		},
		{
			name:          "trailing punctuation is kept outside the token",
			text:          "@yoshinari、 確認",
			wantOut:       "<@U102>、 確認",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:           "punctuation before text without space stays inside the token",
			text:           "@yoshinari、確認",
			wantOut:        "@yoshinari、確認",
			wantUnresolved: []string{"yoshinari、確認"},
		},
		{
			name:          "repeated trailing punctuation is kept outside the token",
			text:          "@yoshinari!!",
			wantOut:       "<@U102>!!",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:          "closing parenthesis is not part of the token",
			text:          "(@yoshinari)",
			wantOut:       "(<@U102>)",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:          "name matches with inner whitespace removed",
			text:          "@吉成達也 さん",
			wantOut:       "<@U102> さん",
			wantConverted: []Conversion{{Token: "吉成達也", UserID: 102}},
		},
		{
			name:           "trailing punctuation inside a name token blocks the match",
			text:           "@吉成達也さん、",
			wantOut:        "@吉成達也さん、",
			wantUnresolved: []string{"吉成達也さん"},
		},
		{
			name:           "name with inner whitespace is not split into tokens",
			text:           "@吉成 達也",
			wantOut:        "@吉成 達也",
			wantUnresolved: []string{"吉成"},
		},
		{
			name:           "name must equal the whole name without spaces",
			text:           "@HideakiMatsumoto",
			wantOut:        "@HideakiMatsumoto",
			wantUnresolved: []string{"HideakiMatsumoto"},
		},
		{
			name:    "e-mail address is not a mention",
			text:    "mail a@yoshinari.jp",
			wantOut: "mail a@yoshinari.jp",
		},
		{
			name:           "ambiguous name is not converted",
			text:           "@田中 見て",
			wantOut:        "@田中 見て",
			wantUnresolved: []string{"田中"},
		},
		{
			name:           "unknown token is reported as unresolved",
			text:           "@nobody 見て",
			wantOut:        "@nobody 見て",
			wantUnresolved: []string{"nobody"},
		},
		{
			name:    "existing user mention is not converted again",
			text:    "<@U101> 済み",
			wantOut: "<@U101> 済み",
		},
		{
			name:    "existing team and project mentions are not converted again",
			text:    "<@T5> <@project> 済み",
			wantOut: "<@T5> <@project> 済み",
		},
		{
			name:          "plain mention next to existing mention is converted",
			text:          "<@U101> @yoshinari",
			wantOut:       "<@U101> <@U102>",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:    "fenced code block is skipped",
			text:    "```\n@yoshinari\n```",
			wantOut: "```\n@yoshinari\n```",
		},
		{
			name:    "Backlog code block is skipped",
			text:    "{code}\n@yoshinari\n{/code}",
			wantOut: "{code}\n@yoshinari\n{/code}",
		},
		{
			name:          "Backlog code block with language is skipped while text outside is converted",
			text:          "{code:go}@yoshinari{/code} @yoshinari",
			wantOut:       "{code:go}@yoshinari{/code} <@U102>",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:    "inline code span is skipped",
			text:    "`@yoshinari` を見て",
			wantOut: "`@yoshinari` を見て",
		},
		{
			name:          "unclosed backtick does not hide the mention after it",
			text:          "` @yoshinari",
			wantOut:       "` <@U102>",
			wantConverted: []Conversion{{Token: "yoshinari", UserID: 102}},
		},
		{
			name:          "userId match is case-insensitive for ASCII",
			text:          "@Keisuke.Miura",
			wantOut:       "<@U101>",
			wantConverted: []Conversion{{Token: "Keisuke.Miura", UserID: 101}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, converted, unresolved := Convert(tt.text, testUsers)
			if out != tt.wantOut {
				t.Errorf("out = %q, want %q", out, tt.wantOut)
			}
			if !reflect.DeepEqual(converted, tt.wantConverted) {
				t.Errorf("converted = %#v, want %#v", converted, tt.wantConverted)
			}
			if !reflect.DeepEqual(unresolved, tt.wantUnresolved) {
				t.Errorf("unresolved = %#v, want %#v", unresolved, tt.wantUnresolved)
			}
		})
	}
}

func TestApplyWithoutCandidateMakesNoAPICall(t *testing.T) {
	var buf bytes.Buffer
	const text = "確認お願いします"

	got := Apply(context.Background(), nil, "PROJ", text, &buf)

	if got != text {
		t.Errorf("Apply() = %q, want %q", got, text)
	}
	if buf.Len() != 0 {
		t.Errorf("Apply() wrote %q, want nothing", buf.String())
	}
}
