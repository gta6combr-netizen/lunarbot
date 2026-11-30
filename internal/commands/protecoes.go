package commands

// mediaProtections lists the per-group media guards. Each entry becomes a
// toggle command backed by group_features, same as antiflood/antilink.
var mediaProtections = []struct {
	Name  string
	Label string
}{
	{"antiimg", "Anti-imagem"},
	{"antiaudio", "Anti-áudio"},
	{"antivideo", "Anti-vídeo"},
	{"antidoc", "Anti-documento"},
	{"antisticker", "Anti-figurinha"},
	{"anticontato", "Anti-contato"},
	{"anticatalogo", "Anti-catálogo"},
	{"antiloc", "Anti-localização"},
	{"antilinkgp", "Ant link de grupo"},
	{"antilinkhard", "Antilink rígido"},
}

func registerProtecoes(r *Registry) {
	for _, p := range mediaProtections {
		toggleGroupFeature(r, p.Name, p.Name, p.Label)
	}
	r.Register(&Command{
		Name: "protecoes", Aliases: []string{"protecoesativas"}, Category: "admin", Admin: true, OnlyGroup: true,
		Description: "Lista as proteções ativas neste grupo",
		Execute: func(ctx *Context) error {
			var on, off string
			for _, p := range mediaProtections {
				name := p.Label
				if ctx.DB.GetGroupFeature(ctx.From.String(), p.Name) {
					on += "✅ " + name + "\n"
				} else {
					off += "❌ " + name + "\n"
				}
			}
			if on == "" {
				on = "(nenhuma)\n"
			}
			return ctx.Reply("🛡️ *Proteções do grupo*\n\n*Ativas:*\n" + on + "\n*Desativadas:*\n" + off +
				"\nAtive/desative com *" + ctx.Prefix + "<proteção> 1/0*.")
		},
	})
}
