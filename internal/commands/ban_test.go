package commands

import (
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestOwnerPrivateBanRequestRequiresExplicitGroupAndTarget(t *testing.T) {
	group := types.NewJID("120363000000000000-123456", types.GroupServer)
	target := "+5522999999999"

	gotGroup, gotTarget, err := parseOwnerPrivateBanRequest(group.String()+" "+target, ".ban "+group.String()+" "+target, ".")
	if err != nil {
		t.Fatalf("valid explicit request rejected: %v", err)
	}
	if !sameBanJID(gotGroup, group) || gotTarget != target {
		t.Fatalf("parsed request = (%s, %q), want (%s, %q)", gotGroup, gotTarget, group, target)
	}

	gotGroup, gotTarget, err = parseOwnerPrivateBanRequest(group.String()+" "+target, "por favor expulse "+target+" do grupo "+group.String(), ".")
	if err != nil || !sameBanJID(gotGroup, group) || gotTarget != target {
		t.Fatalf("natural-language request with both exact identifiers should be safe: (%s, %q, %v)", gotGroup, gotTarget, err)
	}
	otherGroup := types.NewJID("120363000000000000-654321", types.GroupServer)
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" "+target, "expulse "+target+" do grupo "+group.String()+" ou "+otherGroup.String(), "."); err == nil {
		t.Fatal("multiple destination groups must be treated as ambiguous")
	}
	otherTarget := "5522888888888"
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" "+target, "expulse "+target+" e "+otherTarget+" do grupo "+group.String(), "."); err == nil {
		t.Fatal("multiple target identifiers must be treated as ambiguous")
	}
	if _, _, err := parseOwnerPrivateBanRequest(otherGroup.String()+" "+target, "expulse "+target+" do grupo "+group.String(), "."); err == nil {
		t.Fatal("the AI must not substitute a group that was not in the message")
	}
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" "+otherTarget, "expulse "+target+" do grupo "+group.String(), "."); err == nil {
		t.Fatal("the AI must not substitute a target that was not in the message")
	}
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" "+target, "a pessoa "+target+" está no grupo "+group.String(), "."); err == nil {
		t.Fatal("mentioning identifiers without an explicit ban request must not act")
	}
	if _, _, err := parseOwnerPrivateBanRequest("grupo-alguns "+target, ".ban grupo-alguns "+target, "."); err == nil {
		t.Fatal("group names must not be accepted in place of an exact group JID")
	}
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" João", ".ban "+group.String()+" João", "."); err == nil {
		t.Fatal("target names must not be accepted in place of an exact number or JID")
	}
	if _, _, err := parseOwnerPrivateBanRequest(group.String()+" "+target+" extra", ".ban "+group.String()+" "+target+" extra", "."); err == nil {
		t.Fatal("requests with extra identifiers or arguments must be rejected")
	}
}

func TestOwnerPrivateBanAcceptsOnlyGroupJIDsAndUserTargets(t *testing.T) {
	if _, _, err := parseOwnerPrivateBanRequest("120363000000000000-123456@s.whatsapp.net 5522999999999", ".ban 120363000000000000-123456@s.whatsapp.net 5522999999999", "."); err == nil {
		t.Fatal("a user JID must not be accepted as the group")
	}
	if _, _, err := parsePrivateBanTarget("120363000000000000-123456@g.us"); err == nil {
		t.Fatal("a group JID must not be accepted as the participant")
	}
	if _, _, err := parsePrivateBanTarget("someone"); err == nil {
		t.Fatal("a display name must not be accepted as a participant identifier")
	}
	if _, _, err := parsePrivateBanTarget("12345"); err == nil {
		t.Fatal("a too-short number must be rejected")
	}
	if _, _, err := parsePrivateBanTarget("5522999999999@s.whatsapp.net"); err != nil {
		t.Fatalf("an exact user JID should be accepted: %v", err)
	}
}

func TestOwnerPrivateBanMustUseUniqueJoinedGroupJID(t *testing.T) {
	wanted := types.NewJID("120363000000000000-123456", types.GroupServer)
	other := types.NewJID("120363000000000000-654321", types.GroupServer)
	if got := uniqueJoinedGroupMatchCount(wanted, []types.JID{other}); got != 0 {
		t.Fatalf("nonmatching group count = %d, want 0", got)
	}
	if got := uniqueJoinedGroupMatchCount(wanted, []types.JID{wanted}); got != 1 {
		t.Fatalf("matching group count = %d, want 1", got)
	}
	if got := uniqueJoinedGroupMatchCount(wanted, []types.JID{wanted, wanted}); got != 2 {
		t.Fatalf("duplicate group count = %d, want 2 so the caller can fail closed", got)
	}
}

func TestResolvePrivateBanTargetRequiresOneGroupMember(t *testing.T) {
	phone := types.NewJID("5522999999999", types.DefaultUserServer)
	lid := types.NewJID("lid-123", types.HiddenUserServer)
	info := &types.GroupInfo{Participants: []types.GroupParticipant{{JID: phone, LID: lid, PhoneNumber: phone}}}

	got, err := resolvePrivateBanTarget(info, "+55-22-99999-9999", nil)
	if err != nil {
		t.Fatalf("unique phone target rejected: %v", err)
	}
	if !sameBanJID(got, phone) {
		t.Fatalf("removal JID = %s, want participant JID %s", got, phone)
	}

	got, err = resolvePrivateBanTarget(info, lid.String(), nil)
	if err != nil {
		t.Fatalf("exact participant LID rejected: %v", err)
	}
	if !sameBanJID(got, phone) {
		t.Fatalf("LID resolved to %s, want participant's primary JID %s", got, phone)
	}

	if _, err := resolvePrivateBanTarget(&types.GroupInfo{}, phone.User, nil); err == nil || !strings.Contains(err.Error(), "nenhum participante") {
		t.Fatalf("non-member target should be rejected clearly, got: %v", err)
	}
}

func TestResolvePrivateBanTargetRejectsAmbiguousPhone(t *testing.T) {
	phone := types.NewJID("5522999999999", types.DefaultUserServer)
	first := types.GroupParticipant{
		JID:         types.NewJID("lid-first", types.HiddenUserServer),
		PhoneNumber: phone,
	}
	second := types.GroupParticipant{
		JID:         types.NewJID("lid-second", types.HiddenUserServer),
		PhoneNumber: phone,
	}
	info := &types.GroupInfo{Participants: []types.GroupParticipant{first, second}}

	if _, err := resolvePrivateBanTarget(info, phone.User, nil); err == nil || !strings.Contains(err.Error(), "mais de um participante") {
		t.Fatalf("ambiguous phone must be rejected, got: %v", err)
	}
}

func TestRemoteBanRequiresBotAdminInDestinationGroup(t *testing.T) {
	botJID := types.NewJID("5522999999999", types.DefaultUserServer)
	botLID := types.NewJID("bot-lid", types.HiddenUserServer)
	info := &types.GroupInfo{Participants: []types.GroupParticipant{{JID: botJID}}}
	if botHasAdminPermission(info, botJID, botLID, nil) {
		t.Fatal("a non-admin bot must not be allowed to remove a participant")
	}

	info.Participants[0].IsAdmin = true
	if !botHasAdminPermission(info, botJID, botLID, nil) {
		t.Fatal("an admin bot should pass the destination-group permission check")
	}

	info.Participants[0] = types.GroupParticipant{JID: types.NewJID("other", types.DefaultUserServer), LID: botLID, IsSuperAdmin: true}
	if !botHasAdminPermission(info, botJID, botLID, nil) {
		t.Fatal("the bot's paired LID should identify its admin participant entry")
	}
}

func TestPrivateBanPhoneComparisonNormalizesBrazilianMobileNinthDigit(t *testing.T) {
	if !sameBanPhone("5522999999999", "552299999999") {
		t.Fatal("Brazilian numbers with and without the mobile ninth digit should match")
	}
}
