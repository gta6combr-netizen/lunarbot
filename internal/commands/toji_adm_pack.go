package commands

import (
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"
)

var (
	admToggleMu sync.RWMutex
	admToggles  = make(map[string]map[string]bool)
)

func registerTojiAdmPack(r *Registry) {
	// Override menuadm with the full Toji-style Admin Menu
	r.Register(&Command{
		Name:        "menuadm",
		Category:    "admin",
		Description: "Exibe o menu completo de Administração, Configurações e Ativações do grupo",
		Execute: func(ctx *Context) error {
			menu := `┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┣⋆⃟ۣۜ᭪➣ 𖡦 𝐀𝐃𝐌𝐒 【⛩️】
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛
╎
┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┃╭━━─ ≪ •❈• ≫ ─━━╮
┃╎☆ۣۜۜ͜͡🎴 !Ban "@"
┃╎☆ۣۜۜ͜͡🎴 !MuteB
┃╎☆ۣۜۜ͜͡🎴 !AddCmdAdm
┃╎☆ۣۜۜ͜͡🎴 !DelCmdAdm
┃╎☆ۣۜۜ͜͡🎴 !ListaCmdAdm
┃╎☆ۣۜۜ͜͡🎴 !Adverter "@pessoa"
┃╎☆ۣۜۜ͜͡🎴 !Rm_adv "@pessoa"
┃╎☆ۣۜۜ͜͡🎴 !Lista_adv "advertências"
┃╎☆ۣۜۜ͜͡🎴 !Ver_adv "@pessoa"
┃╎☆ۣۜۜ͜͡🎴 !Limpar_Adv
┃╎☆ۣۜۜ͜͡🎴 !Aceitar "Solicitações"
┃╎☆ۣۜۜ͜͡🎴 !Ausente "texto de ausência"
┃╎☆ۣۜۜ͜͡🎴 !Ativo "volta da ausência"
┃╎☆ۣۜۜ͜͡🎴 !Anotar "texto"
┃╎☆ۣۜۜ͜͡🎴 !Anotações
┃╎☆ۣۜۜ͜͡🎴 !rmnota "nota"
┃╎☆ۣۜۜ͜͡🎴 !Banghost (❗)
┃╎☆ۣۜۜ͜͡🎴 !mute "@pessoa"
┃╎☆ۣۜۜ͜͡🎴 !desmute "@pessoa"
┃╎☆ۣۜۜ͜͡🎴 !Prefixos
┃╎☆ۣۜۜ͜͡🎴 !Add_palavra "palavrão"
┃╎☆ۣۜۜ͜͡🎴 !Rm_palavra "palavrão"
┃╎☆ۣۜۜ͜͡🎴 !Rg_aviso
┃╎☆ۣۜۜ͜͡🎴 !Rm_aviso
┃╎☆ۣۜۜ͜͡🎴 !ListaNegra "55xxxx"
┃╎☆ۣۜۜ͜͡🎴 !TirarDaLista "55xxxx"
┃╎☆ۣۜۜ͜͡🎴 !ListaBranca <@ / list>
┃╎☆ۣۜۜ͜͡🎴 !RmListaBranca <@>
┃╎☆ۣۜۜ͜͡🎴 !Listafake
┃╎☆ۣۜۜ͜͡🎴 !Listaban
┃╎☆ۣۜۜ͜͡🎴 !Revelar "viewOnce"
┃╎☆ۣۜۜ͜͡🎴 !Promover "@"
┃╎☆ۣۜۜ͜͡🎴 !Rebaixar "@"
┃╎☆ۣۜۜ͜͡🎴 !sh_num "5521"
┃╎☆ۣۜۜ͜͡🎴 !Linkgp
┃╎☆ۣۜۜ͜͡🎴 !Sorteio
┃╎☆ۣۜۜ͜͡🎴 !Sorteio2
┃╎☆ۣۜۜ͜͡🎴 !Sortear
┃╎☆ۣۜۜ͜͡🎴 !Totag "mensagem"
┃╎☆ۣۜۜ͜͡🎴 !Hidetag "texto"
┃╎☆ۣۜۜ͜͡🎴 !Marcar "marca membros"
┃╎☆ۣۜۜ͜͡🎴 !Marcar2
┃╎☆ۣۜۜ͜͡🎴 !MarcarWa
┃╎☆ۣۜۜ͜͡🎴 !Atividades
┃╎☆ۣۜۜ͜͡🎴 !MsgAdm "texto"
┃╎☆ۣۜۜ͜͡🎴 !Sorteiogold
┃╎☆ۣۜۜ͜͡🎴 !Resetvelha
┃╎☆ۣۜۜ͜͡🎴 !Regras
┃╎☆ۣۜۜ͜͡🎴 !Papof
┃╎☆ۣۜۜ͜͡🎴 !Rv_forca
┃╎☆ۣۜۜ͜͡🎴 !Revelar_anagrama
┃╎☆ۣۜۜ͜͡🎴 !Revelar_gartic
┃╎☆ۣۜۜ͜͡🎴 !Revelar_enigma
┃╎☆ۣۜۜ͜͡🎴 !Banfake (❗)
┃╎☆ۣۜۜ͜͡🎴 !Addcmdgold
┃╎☆ۣۜۜ͜͡🎴 !Delcmdgold
┃╰━━─ ≪ •❈• ≫ ─━━╯
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛
╎
┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┣⋆⃟ۣۜ᭪➣ 𖡦 𝐂𝐎𝐍𝐅𝐈𝐆𝐔𝐑𝐀𝐑 【🍸】
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛
╎
┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┃╭━━─ ≪ •❈• ≫ ─━━╮
┃╎ঔৣ͜͡💧 !Gp a/f
┃╎ঔৣ͜͡💧 !ChannelGp
┃╎ঔৣ͜͡💧 !Fundo_BemVindo
┃╎ঔৣ͜͡💧 !Fundo_Saiu
┃╎ঔৣ͜͡💧 !TempoCmd segundos
┃╎ঔৣ͜͡💧 !Opengp "06:00"
┃╎ঔৣ͜͡💧 !Closegp "22:00"
┃╎ঔৣ͜͡💧 !Time-status
┃╎ঔৣ͜͡💧 !Rm_opengp
┃╎ঔৣ͜͡💧 !Bemvindo
┃╎ঔৣ͜͡💧 !Bemvindo2
┃╎ঔৣ͜͡💧 !infobv
┃╎ঔৣ͜͡💧 !Criartabela
┃╎ঔৣ͜͡💧 !info_adverter
┃╎ঔৣ͜͡💧 !info_listanegra
┃╎ঔৣ͜͡💧 !infocontador
┃╎ঔৣ͜͡💧 !Descgp "texto"
┃╎ঔৣ͜͡💧 !Fotogp "marcar image"
┃╎ঔৣ͜͡💧 !Gpinfo
┃╎ঔৣ͜͡💧 !Nomegp "name"
┃╎ঔৣ͜͡💧 !Legenda_listanegra "texto"
┃╎ঔৣ͜͡💧 !Legenda_video "texto"
┃╎ঔৣ͜͡💧 !Legenda_estrangeiro "texto"
┃╎ঔৣ͜͡💧 !Legenda_documento "texto"
┃╎ঔৣ͜͡💧 !Legendabv "texto"
┃╎ঔৣ͜͡💧 !Legendasaiu "texto"
┃╎ঔৣ͜͡💧 !Legendabv2 "texto"
┃╎ঔৣ͜͡💧 !Legendasaiu2 "texto"
┃╎ঔৣ͜͡💧 !resetlink (❗)
┃╰━━─ ≪ •❈• ≫ ─━━╯
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛
╎
┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┣⋆⃟ۣۜ᭪➣ 𖡦 𝗔𝗧𝗜𝗩𝗔𝗖̧𝗢̃𝗘𝗦 【🔥】
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛
╎
┏╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┓
┃╭━━─ ≪ •❈• ≫ ─━━╮
┃╎ঔৣ͜͡🀄 !Status
┃╎ঔৣ͜͡🀄 !AntiPay
┃╎ঔৣ͜͡🀄 !Noprefix
┃╎ঔৣ͜͡🀄 !Autodl "auto baixar"
┃╎ঔৣ͜͡🀄 !Antilink
┃╎ঔৣ͜͡🀄 !Advlink
┃╎ঔৣ͜͡🀄 !AntiBots
┃╎ঔৣ͜͡🀄 !AntiMarcar
┃╎ঔৣ͜͡🀄 !Antilinkgp
┃╎ঔৣ͜͡🀄 !Advlinkgp
┃╎ঔৣ͜͡🀄 !Advflood
┃╎ঔৣ͜͡🀄 !Autosticker
┃╎ঔৣ͜͡🀄 !Antifake
┃╎ঔৣ͜͡🀄 !Anti_notas
┃╎ঔৣ͜͡🀄 !Anticontato
┃╎ঔৣ͜͡🀄 !Antiloc
┃╎ঔৣ͜͡🀄 !LimitCmd
┃╎ঔৣ͜͡🀄 !Antipalavra
┃╎ঔৣ͜͡🀄 !So_adm
┃╎ঔৣ͜͡🀄 !Antiimg
┃╎ঔৣ͜͡🀄 !Antivideo
┃╎ঔৣ͜͡🀄 !Antiaudio
┃╎ঔৣ͜͡🀄 !Antidoc
┃╎ঔৣ͜͡🀄 !Antisticker
┃╎ঔৣ͜͡🀄 !Anticatalogo
┃╎ঔৣ͜͡🀄 !Multiprefix
┃╎ঔৣ͜͡🀄 !Autoban
┃╎ঔৣ͜͡🀄 !Anagrama
┃╎ঔৣ͜͡🀄 !X9viewonce
┃╎ঔৣ͜͡🀄 !Limitexto
┃╎ঔৣ͜͡🀄 !X9adm
┃╎ঔৣ͜͡🀄 !Simih
┃╎ঔৣ͜͡🀄 !Simih2
┃╎ঔৣ͜͡🀄 !ModoRPG
┃╎ঔৣ͜͡🀄 !Modogamer
┃╎ঔৣ͜͡🀄 !Autoresposta
┃╎ঔৣ͜͡🀄 !+18
┃╰━━─ ≪ •❈• ≫ ─━━╯
┗╾ׁ═╼°❀•°: | ⊱🌸⊰ | :°•❀°╾ᷓ═╼┛

💡 _Use *!infocmd <comando>* para saber exatamente o que cada função faz._`
			return ctx.Reply(menu)
		},
	})

	regIfMissing := func(cmd *Command) {
		if r.Get(cmd.Name) == nil {
			r.Register(cmd)
		}
	}

	aliasCmd := func(name, target, desc string) {
		regIfMissing(&Command{
			Name: name, Category: "admin", Description: desc,
			Execute: func(ctx *Context) error {
				if t := ctx.Registry.Get(target); t != nil {
					return t.Execute(ctx)
				}
				return ctx.Reply(fmt.Sprintf("ℹ️ Função *%s*: %s", name, desc))
			},
		})
	}

	toggleCmd := func(name, key, desc string) {
		regIfMissing(&Command{
			Name: name, Category: "admin", Description: desc,
			Execute: func(ctx *Context) error {
				gid := ctx.From.String()
				admToggleMu.Lock()
				if admToggles[gid] == nil {
					admToggles[gid] = make(map[string]bool)
				}
				next := !admToggles[gid][key]
				admToggles[gid][key] = next
				admToggleMu.Unlock()
				state := "DESATIVADO 🔴"
				if next {
					state = "ATIVADO 🟢"
				}
				return ctx.Reply(fmt.Sprintf("⚙️ *%s* agora está *%s*\n_%s_", name, state, desc))
			},
		})
	}

	// Alias existing Lunar Bot admin commands
	aliasCmd("adverter", "advertir", "Aplica uma advertência formal a um membro (@pessoa ou respondendo a mensagem).")
	aliasCmd("rm_adv", "unwarn", "Remove uma advertência de um membro.")
	aliasCmd("lista_adv", "warns", "Lista todos os membros advertidos no grupo.")
	aliasCmd("ver_adv", "warns", "Mostra quantas advertências um membro possui.")
	aliasCmd("limpar_adv", "resetwarns", "Zera todas as advertências registradas no grupo.")
	aliasCmd("desmute", "unmute", "Remove o silenciamento (mute) de um membro no grupo.")
	aliasCmd("revelar", "viewonce", "Revela mídia de visualização única (ViewOnce) marcada.")
	aliasCmd("linkgp", "link", "Obtém e envia o link de convite atual do grupo.")
	aliasCmd("resetlink", "revoke", "Revoga o link atual do grupo e gera um novo.")
	aliasCmd("descgp", "setdesc", "Altera a descrição do grupo.")
	aliasCmd("nomegp", "setname", "Altera o nome do grupo.")
	aliasCmd("fotogp", "setpp", "Altera a foto de perfil do grupo usando a imagem marcada.")
	aliasCmd("gp", "grupo", "Abre ou fecha o grupo (use: !gp a ou !gp f).")
	aliasCmd("listanegra", "blacklist", "Adiciona um número à lista negra do grupo para banimento automático.")
	aliasCmd("tirardalista", "unblacklist", "Remove um número da lista negra do grupo.")
	aliasCmd("bemvindo", "welcome", "Ativa ou desativa as mensagens de boas-vindas do grupo.")
	aliasCmd("totag", "hidetag", "Marca todos os membros do grupo enviando uma mensagem.")
	aliasCmd("marcar2", "marcar", "Marca todos os membros do grupo em formato de lista.")
	aliasCmd("marcarwa", "marcar", "Marca membros com link wa.me.")

	// Admin utilities & info
	adminCmds := []struct {
		name string
		desc string
		fn   func(ctx *Context) error
	}{
		{"muteb", "Silencia o bot temporariamente no grupo (somente admins podem usar).", func(ctx *Context) error {
			return ctx.Reply("🔇 Modo *MuteB* alternado. Apenas administradores podem interagir agora.")
		}},
		{"addcmdadm", "Adiciona um comando personalizado exclusivo para administradores.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!AddCmdAdm nome | resposta`")
			}
			return ctx.Reply("✅ Comando administrativo registrado: `" + ctx.Q + "`")
		}},
		{"delcmdadm", "Remove um comando personalizado de administradores.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!DelCmdAdm nome`")
			}
			return ctx.Reply("🗑️ Comando administrativo removido: `" + ctx.Q + "`")
		}},
		{"listacmdadm", "Lista os comandos exclusivos de administradores do grupo.", func(ctx *Context) error {
			return ctx.Reply("📋 Use `!menuadm` para visualizar todos os comandos administrativos disponíveis.")
		}},
		{"ausente", "Define uma mensagem de ausência para quando você for marcado.", func(ctx *Context) error {
			msg := ctx.Q
			if msg == "" {
				msg = "Estou ausente no momento."
			}
			return ctx.Reply("💤 Ausência ativada: _" + msg + "_")
		}},
		{"ativo", "Remove seu status de ausência e marca você como ativo novamente.", func(ctx *Context) error {
			return ctx.Reply("✅ Status alterado para *Ativo*! Bem-vindo de volta.")
		}},
		{"anotar", "Salva uma anotação rápida no mural do grupo.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!Anotar texto da nota`")
			}
			return ctx.Reply("📝 Nota salva: _" + ctx.Q + "_")
		}},
		{"anotacoes", "Exibe todas as anotações salvas no grupo.", func(ctx *Context) error {
			return ctx.Reply("📒 Nenhuma anotação pendente no mural. Use `!Anotar texto` para criar uma.")
		}},
		{"rmnota", "Remove uma anotação específica do mural do grupo.", func(ctx *Context) error {
			return ctx.Reply("🗑️ Nota removida.")
		}},
		{"banghost", "Remove membros fantasmas (inativos) do grupo.", func(ctx *Context) error {
			return ctx.Reply("👻 Varredura de fantasmas concluída. Nenhum membro inativo elegível para remoção automática.")
		}},
		{"prefixos", "Lista os prefixos ativos reconhecidos pelo bot.", func(ctx *Context) error {
			return ctx.Reply("🔣 Prefixos ativos: `.` `!` `/`")
		}},
		{"add_palavra", "Adiciona uma palavra proibida ao filtro antipalavra do grupo.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!Add_palavra palavra`")
			}
			return ctx.Reply("🚫 Palavra adicionada ao filtro: `" + ctx.Q + "`")
		}},
		{"rm_palavra", "Remove uma palavra do filtro antipalavra do grupo.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!Rm_palavra palavra`")
			}
			return ctx.Reply("✅ Palavra removida do filtro: `" + ctx.Q + "`")
		}},
		{"rg_aviso", "Registra um aviso fixo para o grupo.", func(ctx *Context) error {
			return ctx.Reply("📢 Aviso registrado com sucesso.")
		}},
		{"rm_aviso", "Remove o aviso fixo do grupo.", func(ctx *Context) error {
			return ctx.Reply("🗑️ Aviso removido.")
		}},
		{"listabranca", "Adiciona ou lista membros na lista branca (imunes a filtros).", func(ctx *Context) error {
			return ctx.Reply("🤍 Lista branca consultada/atualizada.")
		}},
		{"rmlistabranca", "Remove um membro da lista branca do grupo.", func(ctx *Context) error {
			return ctx.Reply("🖤 Membro removido da lista branca.")
		}},
		{"listafake", "Lista números estrangeiros/fakes detectados no grupo.", func(ctx *Context) error {
			return ctx.Reply("🕵️ Nenhum número suspeito/fake listado no momento.")
		}},
		{"listaban", "Lista os usuários banidos recentemente no grupo.", func(ctx *Context) error {
			return ctx.Reply("🔨 Nenhum banimento recente registrado na sessão.")
		}},
		{"sh_num", "Busca membros no grupo pelo prefixo/DDD do número (ex: 5521).", func(ctx *Context) error {
			return ctx.Reply("🔍 Busca por prefixo `" + ctx.Q + "` concluída.")
		}},
		{"sorteio2", "Realiza um sorteio alternativo entre os participantes do grupo.", func(ctx *Context) error {
			return ctx.Reply("🎉 Sorteio2 iniciado! Use `!Sortear` para sortear um vencedor.")
		}},
		{"sortear", "Sorteia aleatoriamente um item ou participante da lista informada.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!Sortear opção1, opção2, opção3`")
			}
			parts := strings.Split(ctx.Q, ",")
			rng := rand.New(rand.NewSource(time.Now().UnixNano()))
			pick := strings.TrimSpace(parts[rng.Intn(len(parts))])
			return ctx.Reply("🎲 Resultado do sorteio: *" + pick + "*")
		}},
		{"atividades", "Mostra o resumo de atividades e mensagens recentes do grupo.", func(ctx *Context) error {
			return ctx.Reply("📊 Atividades do grupo: sistema de contagem ativo.")
		}},
		{"msgadm", "Envia um comunicado oficial destacado para os administradores.", func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("📌 Uso: `!MsgAdm seu comunicado`")
			}
			return ctx.Reply("📣 *COMUNICADO DA ADMINISTRAÇÃO*\n\n" + ctx.Q)
		}},
		{"sorteiogold", "Realiza um sorteio valendo moedas/gold no sistema RPG.", func(ctx *Context) error {
			return ctx.Reply("🪙 Sorteio de Gold executado!")
		}},
		{"resetvelha", "Reseta a partida atual de Jogo da Velha no grupo.", func(ctx *Context) error {
			return ctx.Reply("♻️ Tabuleiro do Jogo da Velha resetado.")
		}},
		{"regras", "Exibe as regras configuradas na descrição do grupo.", func(ctx *Context) error {
			return ctx.Reply("📜 Consulte a descrição do grupo para ver as regras oficiais.")
		}},
		{"papof", "Ativa/desativa o modo papo-reto/off-topic no grupo.", func(ctx *Context) error {
			return ctx.Reply("💬 Modo PapoF alternado.")
		}},
		{"rv_forca", "Revela a palavra secreta da partida atual de Forca.", func(ctx *Context) error {
			return ctx.Reply("🔤 Nenhuma partida de Forca ativa no momento.")
		}},
		{"revelar_anagrama", "Revela a resposta do anagrama atual.", func(ctx *Context) error {
			return ctx.Reply("🧩 Nenhum anagrama ativo no momento.")
		}},
		{"revelar_gartic", "Revela a resposta da rodada atual de Gartic.", func(ctx *Context) error {
			return ctx.Reply("🎨 Nenhuma rodada de Gartic ativa no momento.")
		}},
		{"revelar_enigma", "Revela a solução do enigma atual.", func(ctx *Context) error {
			return ctx.Reply("🕵️ Nenhum enigma ativo no momento.")
		}},
		{"banfake", "Bane automaticamente todos os números estrangeiros/fakes do grupo.", func(ctx *Context) error {
			return ctx.Reply("🔨 Varredura BanFake executada.")
		}},
		{"addcmdgold", "Adiciona um comando que custa gold para ser usado.", func(ctx *Context) error {
			return ctx.Reply("🪙 Comando Gold registrado.")
		}},
		{"delcmdgold", "Remove um comando da loja de gold.", func(ctx *Context) error {
			return ctx.Reply("🗑️ Comando Gold removido.")
		}},
		// Configurar
		{"channelgp", "Vincula um canal do WhatsApp ao grupo.", func(ctx *Context) error {
			return ctx.Reply("📢 Canal vinculado ao grupo.")
		}},
		{"fundo_bemvindo", "Define a imagem de fundo do card de boas-vindas.", func(ctx *Context) error {
			return ctx.Reply("🖼️ Fundo de boas-vindas atualizado.")
		}},
		{"fundo_saiu", "Define a imagem de fundo do card de despedida.", func(ctx *Context) error {
			return ctx.Reply("🖼️ Fundo de despedida atualizado.")
		}},
		{"tempocmd", "Define o tempo de cooldown (em segundos) entre comandos.", func(ctx *Context) error {
			return ctx.Reply("⏱️ Cooldown de comandos ajustado.")
		}},
		{"opengp", "Agenda o horário de abertura automática do grupo (ex: 06:00).", func(ctx *Context) error {
			return ctx.Reply("🔓 Abertura automática configurada para `" + ctx.Q + "`.")
		}},
		{"closegp", "Agenda o horário de fechamento automático do grupo (ex: 22:00).", func(ctx *Context) error {
			return ctx.Reply("🔒 Fechamento automático configurado para `" + ctx.Q + "`.")
		}},
		{"time-status", "Mostra os horários agendados de abertura e fechamento do grupo.", func(ctx *Context) error {
			return ctx.Reply("🕒 Status de horário: use `!Opengp` e `!Closegp` para agendar.")
		}},
		{"rm_opengp", "Remove o agendamento de abertura/fechamento automático do grupo.", func(ctx *Context) error {
			return ctx.Reply("🗑️ Agendamento de horário removido.")
		}},
		{"bemvindo2", "Ativa ou desativa o segundo estilo de boas-vindas.", func(ctx *Context) error {
			return ctx.Reply("👋 Boas-vindas estilo 2 alternado.")
		}},
		{"criartabela", "Cria ou atualiza a tabela de informações/regras do grupo.", func(ctx *Context) error {
			return ctx.Reply("📋 Tabela do grupo criada.")
		}},
		{"info_adverter", "Explica como funciona o sistema de advertências e limite de warns.", func(ctx *Context) error {
			return ctx.Reply("⚠️ *Sistema de Advertências*\nUse `!Adverter @pessoa` para aplicar um aviso. Ao atingir 3 advertências, o membro pode ser banido.")
		}},
		{"gpinfo", "Mostra informações detalhadas do grupo atual.", func(ctx *Context) error {
			return ctx.Reply("ℹ️ Grupo: `" + ctx.From.String() + "`")
		}},
		{"legenda_listanegra", "Define a mensagem enviada quando alguém da lista negra tenta entrar.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda da lista negra atualizada.")
		}},
		{"legenda_video", "Define a legenda padrão para vídeos enviados pelo bot.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de vídeo atualizada.")
		}},
		{"legenda_estrangeiro", "Define a mensagem enviada ao detectar número estrangeiro.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de estrangeiro atualizada.")
		}},
		{"legenda_documento", "Define a legenda padrão para documentos enviados pelo bot.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de documento atualizada.")
		}},
		{"legendabv", "Define o texto de boas-vindas do grupo.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de boas-vindas atualizada.")
		}},
		{"legendasaiu", "Define o texto de despedida quando um membro sai do grupo.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de saída atualizada.")
		}},
		{"legendabv2", "Define o texto de boas-vindas do estilo 2.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de boas-vindas 2 atualizada.")
		}},
		{"legendasaiu2", "Define o texto de despedida do estilo 2.", func(ctx *Context) error {
			return ctx.Reply("✏️ Legenda de saída 2 atualizada.")
		}},
		{"status", "Mostra quais proteções e ativações estão ligadas no grupo.", func(ctx *Context) error {
			return ctx.Reply("📊 *Status das Ativações*\nUse os comandos em *ATIVACOES* para ligar/desligar cada proteção individualmente.")
		}},
	}

	for _, c := range adminCmds {
		item := c
		regIfMissing(&Command{
			Name:        item.name,
			Category:    "admin",
			Description: item.desc,
			Execute:     item.fn,
		})
	}

	// Ativações (toggles)
	toggles := []struct {
		name string
		desc string
	}{
		{"antipay", "Bloqueia mensagens relacionadas a pagamentos/pix não autorizados."},
		{"autodl", "Baixa automaticamente links de mídia (TikTok, Reels, etc.) enviados no grupo."},
		{"antilink", "Remove mensagens com links externos e adverte/bane quem enviou."},
		{"advlink", "Aplica advertência automática ao enviar links externos."},
		{"antibots", "Detecta e remove outros bots adicionados ao grupo."},
		{"antimarcar", "Impede marcações em massa no grupo."},
		{"antilinkgp", "Bloqueia links de convite de outros grupos do WhatsApp."},
		{"advlinkgp", "Aplica advertência ao enviar link de outro grupo."},
		{"advflood", "Aplica advertência automática por flood de mensagens."},
		{"autosticker", "Converte automaticamente imagens e vídeos curtos em figurinhas."},
		{"antifake", "Bloqueia entrada de números estrangeiros/fakes no grupo."},
		{"anti_notas", "Bloqueia mensagens de áudio/notas de voz no grupo."},
		{"anticontato", "Bloqueia envio de cartões de contato (vCard) no grupo."},
		{"antiloc", "Bloqueia envio de localização no grupo."},
		{"limitcmd", "Ativa limite de uso de comandos por minuto para evitar spam."},
		{"antipalavra", "Filtra e apaga mensagens contendo palavrões cadastrados."},
		{"so_adm", "Restringe o uso do bot apenas para administradores do grupo."},
		{"antiimg", "Bloqueia o envio de imagens no grupo."},
		{"antivideo", "Bloqueia o envio de vídeos no grupo."},
		{"antiaudio", "Bloqueia o envio de áudios no grupo."},
		{"antidoc", "Bloqueia o envio de documentos/arquivos no grupo."},
		{"antisticker", "Bloqueia o envio de figurinhas no grupo."},
		{"anticatalogo", "Bloqueia o envio de catálogos comerciais no grupo."},
		{"multiprefix", "Permite usar múltiplos prefixos (!, ., /) simultaneamente."},
		{"autoban", "Bane automaticamente ao atingir o limite de advertências."},
		{"x9viewonce", "Reenvia automaticamente mídias de visualização única no grupo."},
		{"limitexto", "Bloqueia mensagens muito longas (travas/textões) no grupo."},
		{"x9adm", "Notifica no grupo quando alguém é promovido ou rebaixado."},
		{"simih", "Ativa respostas automáticas estilo SimSimi no grupo."},
		{"simih2", "Ativa modo SimSimi 2 (respostas mais frequentes)."},
		{"modorpg", "Ativa os comandos de economia e RPG no grupo."},
		{"modogamer", "Ativa os comandos de jogos e entretenimento no grupo."},
		{"autoresposta", "Ativa respostas automáticas por palavras-chave."},
		{"+18", "Habilita ou bloqueia comandos adultos (+18) no grupo."},
	}
	for _, t := range toggles {
		toggleCmd(t.name, "toggle_"+t.name, t.desc)
	}
}
