package commands

import (
	"context"
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// executeOwnerPrivateBan is intentionally stricter than the group command:
// both the destination group and the participant must be supplied explicitly.
func executeOwnerPrivateBan(ctx *Context) error {
	groupJID, targetInput, err := parseOwnerPrivateBanRequest(ctx.Q, ctx.Body, ctx.Prefix)
	if err != nil {
		return ctx.Reply("❗ " + err.Error() + "\n" + ownerPrivateBanUsage(ctx.Prefix))
	}

	raw := ctx.Bot.Raw()
	if raw == nil || raw.Store == nil {
		return ctx.Reply("❌ Não consegui verificar os grupos do bot agora.")
	}

	joined, err := raw.GetJoinedGroups(context.Background())
	if err != nil {
		return ctx.Reply("❌ Não consegui consultar os grupos do bot: " + err.Error())
	}
	joinedIDs := make([]types.JID, 0, len(joined))
	groupName := ""
	for _, group := range joined {
		joinedIDs = append(joinedIDs, group.JID)
		if sameBanJID(group.JID, groupJID) {
			groupName = group.Name
		}
	}
	if uniqueJoinedGroupMatchCount(groupJID, joinedIDs) != 1 {
		return ctx.Reply("❗ Não encontrei exatamente esse grupo entre os grupos atuais do bot. Consulte " + ctx.Prefix + "listgrupos e use o JID completo.")
	}

	// The cached roster may be several minutes old; refresh it before checking
	// bot admin status and whether the explicit target is still a member.
	ctx.Bot.InvalidateGroupCache(groupJID)
	info, err := ctx.Bot.GetGroupInfo(context.Background(), groupJID)
	if err != nil || info == nil {
		return ctx.Reply("❌ Não consegui verificar os participantes do grupo de destino.")
	}
	var botJID types.JID
	if raw.Store.ID != nil {
		botJID = raw.Store.ID.ToNonAD()
	}
	if !botHasAdminPermission(info, botJID, raw.Store.LID.ToNonAD(), ctx.Bot.ResolvePN) {
		return ctx.Reply("🤖 O bot precisa ser administrador do grupo de destino para remover alguém.")
	}

	target, err := resolvePrivateBanTarget(info, targetInput, ctx.Bot.ResolvePN)
	if err != nil {
		return ctx.Reply("❗ " + err.Error())
	}
	if _, err = raw.UpdateGroupParticipants(context.Background(), groupJID, []types.JID{target}, whatsmeow.ParticipantChangeRemove); err != nil {
		return ctx.Reply("❌ Erro ao remover do grupo: " + err.Error())
	}
	ctx.Bot.InvalidateGroupCache(groupJID)

	if groupName == "" {
		groupName = groupJID.String()
	}
	return ctx.Reply(fmt.Sprintf("🥾 O participante `%s` foi removido de `%s` (`%s`).", target.String(), groupName, groupJID.String()))
}

func ownerPrivateBanUsage(prefix string) string {
	if prefix == "" {
		prefix = "."
	}
	return fmt.Sprintf("🔒 No privado, use `%sban <JID-do-grupo> <número-com-DDI-ou-JID-exato-do-alvo>`. Consulte `%slistgrupos`; nomes não são aceitos para evitar qualquer adivinhação.", prefix, prefix)
}

func parseOwnerPrivateBanRequest(q, body, prefix string) (types.JID, string, error) {
	sourceGroup, sourceTarget, sourceTargetKey, err := explicitPrivateBanIdentifiers(body, prefix)
	if err != nil {
		return types.EmptyJID, "", err
	}

	args := strings.Fields(q)
	if len(args) == 2 {
		groupJID, parseErr := types.ParseJID(args[0])
		if parseErr != nil || groupJID.IsEmpty() || groupJID.Server != types.GroupServer {
			return types.EmptyJID, "", fmt.Errorf("o grupo precisa ser informado pelo JID completo")
		}
		groupJID = groupJID.ToNonAD()
		targetJID, targetPhone, parseErr := parsePrivateBanTarget(args[1])
		if parseErr != nil {
			return types.EmptyJID, "", parseErr
		}
		if !sameBanJID(groupJID, sourceGroup) || privateBanTargetKey(targetJID, targetPhone) != sourceTargetKey {
			return types.EmptyJID, "", fmt.Errorf("o comando precisa usar os mesmos identificadores explícitos da mensagem")
		}
		return groupJID, args[1], nil
	}

	// Natural-language requests can contain extra words, but the source text
	// still has to yield exactly one group JID and one target identifier. A
	// prefixed command is kept strict and never accepts extra parameters.
	if isPrefixedPrivateBanCommand(body, prefix) {
		return types.EmptyJID, "", fmt.Errorf("o comando privado exige exatamente um JID de grupo e um identificador de alvo")
	}
	return sourceGroup, sourceTarget, nil
}

func explicitPrivateBanIdentifiers(body, prefix string) (types.JID, string, string, error) {
	if !hasPrivateBanIntent(body, prefix) {
		return types.EmptyJID, "", "", fmt.Errorf("não identifiquei um pedido explícito para banir ou expulsar")
	}

	groups := make(map[string]types.JID)
	targets := make(map[string]string)
	for _, raw := range strings.Fields(body) {
		token := strings.Trim(raw, "`'\"()[]{}<>,;:!?.")
		if token == "" {
			continue
		}
		if group, err := types.ParseJID(token); err == nil && !group.IsEmpty() && group.Server == types.GroupServer {
			group = group.ToNonAD()
			groups[group.String()] = group
			continue
		}
		jid, phone, err := parsePrivateBanTarget(token)
		if err == nil {
			key := privateBanTargetKey(jid, phone)
			if key != "" {
				targets[key] = token
			}
		}
	}
	if len(groups) != 1 {
		return types.EmptyJID, "", "", fmt.Errorf("informe um único JID de grupo explícito")
	}
	if len(targets) != 1 {
		return types.EmptyJID, "", "", fmt.Errorf("informe um único número ou JID explícito do alvo")
	}
	var group types.JID
	for _, candidate := range groups {
		group = candidate
	}
	var target, targetKey string
	for key, candidate := range targets {
		target, targetKey = candidate, key
	}
	return group, target, targetKey, nil
}

func privateBanTargetKey(jid types.JID, phone string) string {
	if phone != "" {
		return "phone:" + normalizeBanPhone(phone)
	}
	if !jid.IsEmpty() && (jid.Server == types.DefaultUserServer || jid.Server == types.HiddenUserServer) {
		return "jid:" + jid.ToNonAD().String()
	}
	return ""
}

func hasPrivateBanIntent(body, prefix string) bool {
	for _, raw := range strings.Fields(body) {
		word := strings.Trim(raw, "`'\"()[]{}<>,;:!?.")
		if prefix != "" {
			word = strings.TrimPrefix(word, prefix)
		}
		switch strings.ToLower(word) {
		case "ban", "bane", "bana", "banir", "banindo", "kick", "expulsa", "expulse", "expulsar", "remove", "remova", "remover", "tira", "tire", "tirar", "chuta", "chutar":
			return true
		}
	}
	return false
}

func isPrefixedPrivateBanCommand(body, prefix string) bool {
	if prefix == "" {
		return false
	}
	fields := strings.Fields(body)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], prefix) {
		return false
	}
	command := strings.ToLower(strings.TrimPrefix(fields[0], prefix))
	switch command {
	case "ban", "kick", "expulsar":
		return true
	default:
		return false
	}
}

func uniqueJoinedGroupMatchCount(group types.JID, joined []types.JID) int {
	matches := 0
	for _, candidate := range joined {
		if sameBanJID(group, candidate) {
			matches++
		}
	}
	return matches
}

func parsePrivateBanTarget(raw string) (jid types.JID, phone string, err error) {
	token := strings.TrimSpace(raw)
	if token == "" {
		return types.EmptyJID, "", fmt.Errorf("informe o número completo ou o JID exato do participante")
	}

	// A WhatsApp-style @number in a private message is still an explicit phone
	// number; a full user JID is accepted separately below.
	if strings.HasPrefix(token, "@") && !strings.Contains(token[1:], "@") {
		token = token[1:]
	}
	if strings.Contains(token, "@") {
		parsed, parseErr := types.ParseJID(token)
		if parseErr != nil || parsed.IsEmpty() || (parsed.Server != types.DefaultUserServer && parsed.Server != types.HiddenUserServer) {
			return types.EmptyJID, "", fmt.Errorf("o alvo precisa ser um número ou JID de usuário, não um nome ou grupo")
		}
		parsed = parsed.ToNonAD()
		if parsed.Server == types.DefaultUserServer && onlyASCIIDigits(parsed.User) {
			phone = normalizeBanPhone(parsed.User)
		}
		return parsed, phone, nil
	}

	if !isPhoneToken(token) {
		return types.EmptyJID, "", fmt.Errorf("o alvo precisa ser um número completo ou JID exato, não um nome")
	}
	phone = normalizeBanPhone(cleanDigits(token))
	if len(cleanDigits(token)) < 8 || len(cleanDigits(token)) > 15 {
		return types.EmptyJID, "", fmt.Errorf("o número do alvo precisa conter de 8 a 15 dígitos, incluindo o DDI")
	}
	return types.EmptyJID, phone, nil
}

func isPhoneToken(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if (r >= '0' && r <= '9') || r == '+' || r == '-' || r == '(' || r == ')' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func onlyASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func normalizeBanPhone(value string) string {
	digits := cleanDigits(value)
	// Match the Brazilian mobile-number normalization already used when
	// resolving group senders (55 + DDD + optional ninth digit).
	if strings.HasPrefix(digits, "55") && len(digits) == 13 && digits[4] == '9' {
		return digits[:4] + digits[5:]
	}
	return digits
}

func resolvePrivateBanTarget(info *types.GroupInfo, raw string, resolvePN func(types.JID) types.JID) (types.JID, error) {
	if info == nil {
		return types.EmptyJID, fmt.Errorf("não consegui consultar os participantes do grupo")
	}
	targetJID, targetPhone, err := parsePrivateBanTarget(raw)
	if err != nil {
		return types.EmptyJID, err
	}

	matches := make(map[string]types.JID)
	invalidMatch := false
	for _, participant := range info.Participants {
		if !privateBanParticipantMatches(participant, targetJID, targetPhone, resolvePN) {
			continue
		}
		jid := privateBanParticipantRemovalJID(participant)
		if jid.IsEmpty() || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer) {
			invalidMatch = true
			continue
		}
		matches[jid.String()] = jid
	}
	if invalidMatch {
		return types.EmptyJID, fmt.Errorf("não consegui identificar um JID de participante seguro para remover")
	}
	switch len(matches) {
	case 0:
		return types.EmptyJID, fmt.Errorf("esse número/JID não corresponde a nenhum participante do grupo informado")
	case 1:
		for _, jid := range matches {
			return jid, nil
		}
	default:
		return types.EmptyJID, fmt.Errorf("o identificador corresponde a mais de um participante; informe um JID exato")
	}
	return types.EmptyJID, fmt.Errorf("não foi possível resolver o participante")
}

func privateBanParticipantMatches(participant types.GroupParticipant, targetJID types.JID, targetPhone string, resolvePN func(types.JID) types.JID) bool {
	participantJIDs := []types.JID{participant.JID, participant.LID, participant.PhoneNumber}
	for _, candidate := range participantJIDs {
		if sameBanJID(targetJID, candidate) {
			return true
		}
	}

	participantPN := privateBanParticipantPN(participant, resolvePN)
	if targetPhone != "" && !participantPN.IsEmpty() && sameBanPhone(targetPhone, participantPN.User) {
		return true
	}
	if !targetJID.IsEmpty() && resolvePN != nil {
		resolvedTarget := resolvePN(targetJID).ToNonAD()
		if sameBanJID(resolvedTarget, participantPN) {
			return true
		}
	}
	return false
}

func privateBanParticipantPN(participant types.GroupParticipant, resolvePN func(types.JID) types.JID) types.JID {
	if participant.PhoneNumber.Server == types.DefaultUserServer {
		return participant.PhoneNumber.ToNonAD()
	}
	if participant.JID.Server == types.DefaultUserServer {
		return participant.JID.ToNonAD()
	}
	if resolvePN != nil {
		for _, jid := range []types.JID{participant.JID, participant.LID} {
			if jid.IsEmpty() {
				continue
			}
			resolved := resolvePN(jid).ToNonAD()
			if resolved.Server == types.DefaultUserServer {
				return resolved
			}
		}
	}
	return types.EmptyJID
}

func privateBanParticipantRemovalJID(participant types.GroupParticipant) types.JID {
	jid := participant.JID.ToNonAD()
	if jid.IsEmpty() {
		jid = participant.LID.ToNonAD()
	}
	return jid
}

func sameBanPhone(a, b string) bool {
	a = normalizeBanPhone(a)
	b = normalizeBanPhone(b)
	return a != "" && b != "" && a == b
}

func sameBanJID(a, b types.JID) bool {
	a = a.ToNonAD()
	b = b.ToNonAD()
	return !a.IsEmpty() && !b.IsEmpty() && a == b
}

func botHasAdminPermission(info *types.GroupInfo, botJID, botLID types.JID, resolvePN func(types.JID) types.JID) bool {
	if info == nil {
		return false
	}
	for _, participant := range info.Participants {
		if !participant.IsAdmin && !participant.IsSuperAdmin {
			continue
		}
		candidates := []types.JID{participant.JID, participant.LID, participant.PhoneNumber}
		if resolvePN != nil {
			for _, jid := range []types.JID{participant.JID, participant.LID} {
				if !jid.IsEmpty() {
					candidates = append(candidates, resolvePN(jid))
				}
			}
		}
		for _, candidate := range candidates {
			if sameBanJID(candidate, botJID) || sameBanJID(candidate, botLID) {
				return true
			}
		}
	}
	return false
}
