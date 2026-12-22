package commands

import (
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestParseGiveAmount(t *testing.T) {
	cases := []struct {
		args []string
		want int64
		idx  int
		ok   bool
	}{
		{[]string{"1000"}, 1000, 0, true},
		{[]string{"1.000"}, 1000, 0, true},
		{[]string{"50", "@5511999999999"}, 50, 0, true},
		{[]string{"@5511999999999", "25"}, 25, 1, true},
		{[]string{"50000000000"}, 50000000000, 0, true},
		{[]string{"abc"}, 0, -1, false},
		{[]string{"1000abc"}, 0, -1, false},
		{nil, 0, -1, false},
	}
	for _, c := range cases {
		got, idx, ok := parseGiveAmount(&Context{Args: c.args})
		if ok != c.ok || got != c.want || idx != c.idx {
			t.Fatalf("parseGiveAmount(%v) = (%d, %d, %v), quer (%d, %d, %v)",
				c.args, got, idx, ok, c.want, c.idx, c.ok)
		}
	}
}

func TestResolveGiveTargetSkipsValue(t *testing.T) {
	sender := types.NewJID("5511900000000", types.DefaultUserServer)
	phone := types.NewJID("5511999999999", types.DefaultUserServer)

	// A lone 11-digit value must not be read as the recipient.
	ctx := &Context{PermSender: sender, Args: []string{"50000000000"}}
	if got, bad := resolveGiveTarget(ctx, 0); bad || got != sender {
		t.Fatalf("valor sozinho virou alvo: %s bad=%v", got, bad)
	}

	// An explicit phone after the value still resolves to that phone.
	ctx2 := &Context{PermSender: sender, Args: []string{"1000", "5511999999999"}}
	if got, bad := resolveGiveTarget(ctx2, 0); bad || got != phone {
		t.Fatalf("telefone explícito não resolvido: %s bad=%v", got, bad)
	}

	// An unresolved "@Name" must be flagged, never silently applied to sender.
	ctx3 := &Context{PermSender: sender, Args: []string{"200", "@Fulano"}}
	if got, bad := resolveGiveTarget(ctx3, 0); !bad || !got.IsEmpty() {
		t.Fatalf("menção não resolvida: got=%s bad=%v, quer vazio/bad", got, bad)
	}
}

func TestNormalizeName(t *testing.T) {
	if got := normalizeName("@Ryanderson😍🥰"); got != "ryanderson" {
		t.Fatalf("normalizeName = %q", got)
	}
	if normalizeName("Ryan Derson😍") != normalizeName("@ryanderson") {
		t.Fatal("nomes equivalentes não batem")
	}
}

func TestDisplayNameForJIDString(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		// Raw JIDs and bare numbers must never leak into the chat as email-like
		// "@s.whatsapp.net" strings. Without a contact store they fall back to
		// a clean "+<phone>".
		{"559484364910@s.whatsapp.net", "+559484364910"},
		{"559484364910", "+559484364910"},
		{"+55 94 99999-9999", "+5594999999999"},
		{"lucro-nao-email", "lucro-nao-email"},
	}
	for _, c := range cases {
		ctx := &Context{}
		if got := displayNameForJIDString(ctx, c.raw); got != c.want {
			t.Errorf("displayNameForJIDString(%q) = %q, quer %q", c.raw, got, c.want)
		}
	}
}

func TestDisplayNameForJIDFallback(t *testing.T) {
	ctx := &Context{}
	if got := displayNameForJID(ctx, types.EmptyJID); got != "" {
		t.Errorf("displayNameForJID(empty) = %q, quer vazia", got)
	}
	// A JID with no contact store available must fall back to the phone.
	j := types.NewJID("55229989905049", types.DefaultUserServer)
	if got := displayNameForJID(ctx, j); got != "+55229989905049" {
		t.Errorf("displayNameForJID = %q, quer %q", got, "+55229989905049")
	}
}

func TestFormatWhatsAppNumber(t *testing.T) {
	cases := []struct {
		digits string
		want   string
	}{
		{"5522900012345", "+55 (22) 90001-2345"},
		{"5594999999999", "+55 (94) 99999-9999"},
		{"552298965409", "+55 (22) 9896-5409"},
		{"55229989905049", "+55229989905049"},
		{"1234567890", "+1234567890"},
	}
	for _, c := range cases {
		if got := formatWhatsAppNumber(c.digits); got != c.want {
			t.Errorf("formatWhatsAppNumber(%q) = %q, quer %q", c.digits, got, c.want)
		}
	}
}

func TestDonoLineShowsNumberOutsideGroup(t *testing.T) {
	ctx := &Context{}
	var mentions []string
	// Fora do grupo: nome desconhecido → número WhatsApp sozinho.
	got := donoLine(ctx, "5522900012345", &mentions)
	if got != "+55 (22) 90001-2345" {
		t.Fatalf("donoLine fora do grupo = %q, quer %q", got, "+55 (22) 90001-2345")
	}
	if len(mentions) != 0 {
		t.Fatalf("não deveria haver menções fora do grupo: %v", mentions)
	}
	// Vazio → desconhecido.
	if got := donoLine(ctx, "", &mentions); got != "desconhecido" {
		t.Fatalf("donoLine vazio = %q, quer desconhecido", got)
	}
	// Texto não-numérico → passa o raw.
	if got := donoLine(ctx, "lucro-nao-email", &mentions); got != "lucro-nao-email" {
		t.Fatalf("donoLine raw = %q", got)
	}
}

func TestDonoLineMentionsWhenInGroup(t *testing.T) {
	owner := types.NewJID("5522900012345", types.DefaultUserServer)
	ctx := &Context{
		IsGroup: true,
		GroupInfo: &types.GroupInfo{
			Participants: []types.GroupParticipant{
				{JID: owner, PhoneNumber: owner, DisplayName: "Lucas"},
			},
		},
	}
	var mentions []string
	got := donoLine(ctx, "5522900012345", &mentions)
	if got != "Lucas @5522900012345" {
		t.Fatalf("donoLine no grupo = %q, quer %q", got, "Lucas @5522900012345")
	}
	if len(mentions) != 1 || mentions[0] != "5522900012345@s.whatsapp.net" {
		t.Fatalf("mentions = %v", mentions)
	}
	// Sem número no grupo nem fora: o número só sai quando a pessoa não está
	// de fato no grupo.
	got = donoLine(ctx, "5599999999999", &mentions)
	if got == "" || strings.Contains(got, "@") {
		t.Fatalf("dono fora do grupo não deveria nem mencionar: %q", got)
	}
}
