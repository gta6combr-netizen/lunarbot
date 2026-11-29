package commands

import (
	"fmt"
	"strings"
)

// registerSimi ports the "simi" idea from the SANDRO-MD archive: the bot
// learns message->reply pairs from real group conversation and answers with
// them. Everything is per group, opt-in, and admin controlled.
func registerSimi(r *Registry) {
	toggleGroupFeature(r, "simi", "simi", "Simi (aprender conversa)")

	r.Register(&Command{
		Name: "simistatus", Category: "admin", Admin: true, OnlyGroup: true,
		Description: "Mostra quantos pares o Simi já aprendeu neste grupo",
		Execute: func(ctx *Context) error {
			on := ctx.DB.GetGroupFeature(ctx.From.String(), "simi")
			n := ctx.DB.CountSimiPairs(ctx.From.String())
			state := "❌ desativado"
			if on {
				state = "✅ ativado"
			}
			return ctx.Reply(fmt.Sprintf("🧠 *Simi*: %s\n📚 Pares aprendidos: *%d*\n\nAtive/desative com *%ssimi*.\nLimpe com *%ssimilimpar*.", state, n, ctx.Prefix, ctx.Prefix))
		},
	})

	r.Register(&Command{
		Name: "similimpar", Category: "admin", Admin: true, OnlyGroup: true,
		Description: "Apaga tudo que o Simi aprendeu neste grupo",
		Execute: func(ctx *Context) error {
			n := ctx.DB.CountSimiPairs(ctx.From.String())
			if err := ctx.DB.ClearSimi(ctx.From.String()); err != nil {
				return ctx.Reply("❌ Erro ao limpar: " + err.Error())
			}
			return ctx.Reply(fmt.Sprintf("🧹 *Simi*: %d pares apagados deste grupo.", n))
		},
	})

	r.Register(&Command{
		Name: "simifalar", Aliases: []string{"simifala"}, Category: "utilidades", OnlyGroup: true,
		Description: "Faz o Simi responder com o que aprendeu (.simifalar <texto>)",
		Execute: func(ctx *Context) error {
			if !ctx.DB.GetGroupFeature(ctx.From.String(), "simi") {
				return ctx.Reply("🧠 O Simi está desativado neste grupo. Um admin ativa com *" + ctx.Prefix + "simi*.")
			}
			text := strings.TrimSpace(ctx.Q)
			if text == "" {
				return ctx.Reply("❗ Use: *" + ctx.Prefix + "simifalar <texto>*")
			}
			if reply := ctx.DB.SimiSearch(ctx.From.String(), text); reply != "" {
				return ctx.Reply(reply)
			}
			return ctx.Reply("🤷 Ainda não aprendi nada parecido com isso.")
		},
	})

	// Filtro de palavras proibidas, como o PALAVRAS_PROIBIDA do archive.
	r.Register(&Command{
		Name: "palavrao", Aliases: []string{"bannedword"}, Category: "admin", Admin: true, OnlyGroup: true,
		Description: "Gerencia palavras proibidas (.palavrao add/del/list <palavra>)",
		Execute: func(ctx *Context) error {
			if len(ctx.Args) == 0 || strings.ToLower(ctx.Args[0]) == "list" {
				words := ctx.DB.ListBannedWords(ctx.From.String())
				if len(words) == 0 {
					return ctx.Reply("📭 Nenhuma palavra proibida configurada.")
				}
				return ctx.Reply("🚫 *Palavras proibidas:*\n• " + strings.Join(words, "\n• "))
			}
			sub := strings.ToLower(ctx.Args[0])
			word := strings.TrimSpace(strings.TrimPrefix(ctx.Q, ctx.Args[0]))
			if word == "" {
				return ctx.Reply("❗ Use: *" + ctx.Prefix + "palavrao add|del <palavra>*")
			}
			switch sub {
			case "add":
				if err := ctx.DB.AddBannedWord(ctx.From.String(), word); err != nil {
					return ctx.Reply("❌ Erro: " + err.Error())
				}
				return ctx.Reply("✅ Palavra adicionada ao filtro: *" + word + "*")
			case "del", "remove":
				if err := ctx.DB.RemoveBannedWord(ctx.From.String(), word); err != nil {
					return ctx.Reply("❌ Erro: " + err.Error())
				}
				return ctx.Reply("✅ Palavra removida do filtro: *" + word + "*")
			}
			return ctx.Reply("❗ Use: add, del ou list.")
		},
	})
}
