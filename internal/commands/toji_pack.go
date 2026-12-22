package commands

import (
	"fmt"
	"net/url"
	"strings"
)

func registerTojiPack(r *Registry) {
	regIfMissing := func(cmd *Command) {
		if r.Get(cmd.Name) == nil {
			r.Register(cmd)
		}
	}

	// 1. Sub-menus & Info
	menuRedirects := map[string]string{
		"menubaixar": "downloads",
		"menufig":    "midias",
		"menulogos":  "midias",
		"menuvip":    "utilidades",
		"menugame":   "jogos",
		"menuanime":  "cmds-aleatorios",
		"menudono":   "dono",
		"menuadm":    "admin",
		"menurpg":    "jogos",
	}
	for name, cat := range menuRedirects {
		n, c := name, cat
		regIfMissing(&Command{
			Name: n, Category: "utilidades", Description: "Abre o menu " + c,
			Execute: func(ctx *Context) error {
				if m := ctx.Registry.Get("menu"); m != nil {
					ctx.Q = c
					return m.Execute(ctx)
				}
				return nil
			},
		})
	}

	regIfMissing(&Command{
		Name: "listacmd", Category: "infos", Description: "Lista todos os comandos disponíveis",
		Execute: func(ctx *Context) error {
			all := ctx.Registry.AllUnique()
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("📜 *LISTA DE COMANDOS (%d):*\n\n", len(all)))
			for _, c := range all {
				sb.WriteString(ctx.Prefix + c.Name + " ")
			}
			return ctx.Reply(sb.String())
		},
	})

	regIfMissing(&Command{
		Name: "infocmd", Category: "infos", Description: "Mostra detalhes de um comando (.infocmd <cmd>)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o comando. Ex: `.infocmd play`")
			}
			if m := ctx.Registry.Get("menu"); m != nil {
				return m.Execute(ctx)
			}
			return nil
		},
	})

	infoTips := []struct{ name, desc, msg string }{
		{"configurarbot", "Guia rápido de configuração", "⚙️ *Como configurar:* use `.setprefixo`, `.bemvindo`, `.antilink`, `.ativar_grupo` e `.adddono`."},
		{"infobv", "Info sobre boas-vindas", "👋 Use `.bemvindo` no grupo para ativar/desativar as boas-vindas automáticas."},
		{"infoclosegp", "Info sobre fechar grupo", "🔒 Use `.fechar` / `.abrir` ou `.agendafechar HH:MM <min>` para programar."},
		{"infoadv", "Info sobre advertências", "⚠️ Use `.warn @user [motivo]`, `.unwarn @user` e `.listwarn`."},
		{"info_listanegra", "Info sobre blacklist", "⛔ Use `.blacklist add @user`, `.blacklist del @user` e `.blacklist list`."},
		{"infocontador", "Info sobre ranking de atividade", "📊 Veja os mais ativos com `.rank` e `.perfil`."},
	}
	for _, t := range infoTips {
		it := t
		regIfMissing(&Command{
			Name: it.name, Category: "infos", Description: it.desc,
			Execute: func(ctx *Context) error { return ctx.Reply(it.msg) },
		})
	}

	// 2. Pesquisas
	aiSearch := func(name, desc, promptPrefix string) {
		regIfMissing(&Command{
			Name: name, Category: "infos", Description: desc,
			Execute: func(ctx *Context) error {
				if ctx.Q == "" {
					return ctx.Reply("❗ Informe o termo de pesquisa.")
				}
				ctx.React("🔍")
				out, err := ctx.Bot.AskGeminiWithMedia(promptPrefix+ctx.Q, nil, "")
				if err != nil || out == "" {
					return ctx.Reply("❌ Sem resposta no momento.")
				}
				return ctx.Reply(out)
			},
		})
	}
	aiSearch("gpt", "Pergunta rápida para a IA", "Responda de forma clara e direta em português:\n")
	aiSearch("letra", "Busca letra de música (.letra <nome>)", "Envie a letra completa (ou os trechos principais se muito longa) da música: ")
	aiSearch("dicionario", "Significado de uma palavra", "Explique o significado, classe gramatical e um exemplo de uso da palavra em português: ")
	aiSearch("filme", "Informações de um filme", "Dê um resumo curto, ano, gênero e nota média do filme: ")
	aiSearch("animeinfo", "Informações de um anime", "Dê sinopse curta, gênero e episódios do anime: ")
	aiSearch("book", "Resumo de um livro", "Dê autor, gênero e resumo curto do livro: ")
	aiSearch("noticias", "Principais notícias do dia", "Liste 5 notícias recentes e relevantes do Brasil e do mundo hoje em tópicos curtos. Tema: ")

	regIfMissing(&Command{
		Name: "wikipedia", Aliases: []string{"wiki"}, Category: "infos", Description: "Busca resumo na Wikipedia",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o assunto.")
			}
			var res struct {
				Title   string `json:"title"`
				Extract string `json:"extract"`
			}
			ep := "https://pt.wikipedia.org/api/rest_v1/page/summary/" + url.PathEscape(ctx.Q)
			if err := httpGetJSON(ep, &res); err != nil || res.Extract == "" {
				return ctx.Reply("❌ Artigo não encontrado na Wikipedia.")
			}
			return ctx.Reply(fmt.Sprintf("📚 *%s*\n\n%s", res.Title, res.Extract))
		},
	})

	regIfMissing(&Command{
		Name: "npm", Category: "infos", Description: "Busca pacote no NPM (.npm <pacote>)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe o nome do pacote.")
			}
			var res struct {
				Name        string            `json:"name"`
				Description string            `json:"description"`
				DistTags    map[string]string `json:"dist-tags"`
			}
			if err := httpGetJSON("https://registry.npmjs.org/"+url.PathEscape(ctx.Q), &res); err != nil || res.Name == "" {
				return ctx.Reply("❌ Pacote não encontrado.")
			}
			return ctx.Reply(fmt.Sprintf("📦 *%s* (`v%s`)\n%s", res.Name, res.DistTags["latest"], res.Description))
		},
	})

	// 3. Efeitos de Vídeo (ffmpeg)
	videoFX := []struct {
		name, desc string
		args       []string
	}{
		{"videocontrario", "Inverte o vídeo de trás pra frente", []string{"-vf", "reverse", "-af", "areverse", "-movflags", "faststart"}},
		{"videolento", "Deixa o vídeo em câmera lenta", []string{"-vf", "setpts=1.6*PTS", "-af", "atempo=0.625", "-movflags", "faststart"}},
		{"videorapido", "Acelera o vídeo", []string{"-vf", "setpts=0.5*PTS", "-af", "atempo=2.0", "-movflags", "faststart"}},
	}
	for _, fx := range videoFX {
		spec := fx
		regIfMissing(&Command{
			Name: spec.name, Category: "midias", Description: spec.desc,
			Execute: func(ctx *Context) error {
				data, kind, err := downloadContextMedia(ctx)
				if err != nil || kind != "video" {
					return ctx.Reply("❗ Envie ou responda um vídeo.")
				}
				ctx.React("🎬")
				out, err := runFFmpeg(ctx, data, "mp4", "mp4", spec.args)
				if err != nil {
					return ctx.Reply("❌ Erro ao processar vídeo.")
				}
				return ctx.SendVideo(out, "🎬 Pronto!", false)
			},
		})
	}

	// 4. Efeitos de Áudio (ffmpeg)
	audioFX := []struct {
		name, filter string
	}{
		{"blown", "acrusher=.1:1:64:0:log"},
		{"nightcore", "asetrate=44100*1.25,aresample=44100,atempo=1.05"},
		{"grave", "asetrate=44100*0.8,aresample=44100"},
		{"grave2", "asetrate=44100*0.7,aresample=44100"},
		{"esquilo", "asetrate=44100*1.5,aresample=44100"},
		{"estourar", "volume=12dB"},
		{"estourar2", "volume=20dB"},
		{"bass", "equalizer=f=60:width_type=h:width=50:g=12"},
		{"bass2", "equalizer=f=60:width_type=h:width=50:g=18"},
		{"bass3", "equalizer=f=50:width_type=h:width=60:g=24"},
		{"vozmenino", "asetrate=44100*1.3,aresample=44100"},
		{"reverse", "areverse"},
		{"fat", "asetrate=44100*0.85,aresample=44100,atempo=0.95"},
		{"alto", "volume=8dB"},
		{"deep", "asetrate=44100*0.75,aresample=44100"},
		{"deep1", "asetrate=44100*0.65,aresample=44100"},
		{"speedup", "atempo=1.5"},
		{"audiolento", "atempo=0.7"},
	}
	for _, af := range audioFX {
		spec := af
		regIfMissing(&Command{
			Name: spec.name, Category: "midias", Description: "Efeito de áudio: " + spec.name,
			Execute: func(ctx *Context) error {
				data, kind, err := downloadContextMedia(ctx)
				if err != nil || (kind != "audio" && kind != "video") {
					return ctx.Reply("❗ Responda um áudio.")
				}
				ctx.React("🔊")
				inExt := "ogg"
				if kind == "video" {
					inExt = "mp4"
				}
				out, err := runFFmpeg(ctx, data, inExt, "ogg", []string{"-vn", "-af", spec.filter, "-c:a", "libopus", "-b:a", "48k"})
				if err != nil {
					return ctx.Reply("❌ Erro ao aplicar efeito no áudio.")
				}
				return ctx.SendAudio(out, true)
			},
		})
	}

	// 5. Members
	regIfMissing(&Command{
		Name: "wame", Category: "utilidades", Description: "Gera link wa.me do seu número ou marcado",
		Execute: func(ctx *Context) error {
			t := resolveTarget(ctx)
			if t.IsEmpty() {
				t = ctx.Sender
			}
			pn := ctx.Bot.ResolvePN(t)
			return ctx.Reply("🔗 https://wa.me/" + pn.User)
		},
	})
	regIfMissing(&Command{
		Name: "tagme", Category: "utilidades", Description: "Marca você mesmo no chat",
		Execute: func(ctx *Context) error {
			return ctx.Bot.SendText(ctx.From, mentionTag(ctx.Sender), ctx.Sender.String())
		},
	})
	regIfMissing(&Command{
		Name: "sn", Category: "resenha", Description: "Responde Sim ou Não para uma pergunta",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Faça uma pergunta.")
			}
			ans := []string{"Sim ✅", "Não ❌", "Com certeza 💯", "Talvez 👀"}
			return ctx.Reply("🎱 " + ans[randInt(0, len(ans)-1)])
		},
	})
	regIfMissing(&Command{
		Name: "repetir", Category: "resenha", Description: "Repete o texto enviado",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Escreva algo.")
			}
			return ctx.Reply(ctx.Q)
		},
	})
	regIfMissing(&Command{
		Name: "nick", Category: "utilidades", Description: "Define seu apelido no bot (.nick <nome>)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe seu novo nick.")
			}
			u := ctx.DB.GetUser(ctx.Sender.String())
			u.Nome = ctx.Q
			_ = ctx.DB.SaveUser(u)
			return ctx.Reply("✅ Nick atualizado para *" + ctx.Q + "*!")
		},
	})
	regIfMissing(&Command{
		Name: "fatos", Category: "resenha", Description: "Envia uma curiosidade aleatória",
		Execute: func(ctx *Context) error {
			facts := []string{
				"Polvos têm três corações e sangue azul.",
				"O mel nunca estraga — já acharam potes comestíveis com mais de 3.000 anos.",
				"Bananas são naturalmente levemente radioativas por causa do potássio.",
				"Um dia em Vênus é mais longo do que um ano em Vênus.",
			}
			return ctx.Reply("💡 *Fato:* " + facts[randInt(0, len(facts)-1)])
		},
	})
	regIfMissing(&Command{
		Name: "conselho", Category: "resenha", Description: "Envia um conselho aleatório",
		Execute: func(ctx *Context) error {
			tips := []string{
				"Não discuta com quem não quer entender.",
				"Beba água e durma cedo hoje.",
				"Guarde seus planos em silêncio até dar certo.",
				"Quem não te valoriza na caminhada não merece estar na chegada.",
			}
			return ctx.Reply("🌙 *Conselho:* " + tips[randInt(0, len(tips)-1)])
		},
	})
	regIfMissing(&Command{
		Name: "signo", Category: "resenha", Description: "Previsão rápida do signo (.signo virgem)",
		Execute: func(ctx *Context) error {
			if ctx.Q == "" {
				return ctx.Reply("❗ Informe seu signo. Ex: `.signo leão`")
			}
			out, err := ctx.Bot.AskGeminiWithMedia("Dê um horóscopo bem-humorado e curto (2 frases) de hoje para o signo: "+ctx.Q, nil, "")
			if err != nil || out == "" {
				return ctx.Reply("♈ Hoje é dia de sorte pra *" + ctx.Q + "*!")
			}
			return ctx.Reply("✨ *" + strings.ToUpper(ctx.Q) + ":* " + out)
		},
	})
}
