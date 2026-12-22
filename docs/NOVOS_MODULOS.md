# Novos módulos do LunarBot

Inspirados no menu do SANDRO MD V37, implementados sobre a arquitetura existente
(Go + whatsmeow + SQLite/PostgreSQL + `group_features` + LunarCoins). Nenhum
recurso existente foi removido ou substituído.

## 1. Campo Minado

| Item | Valor |
|---|---|
| Comandos | `.minado [facil\|medio\|dificil]`, `.mina <casa>`, `.minatips`, `.mineshelp`, `.minareset` |
| Sintaxe da casa | `.mina A1` (coluna+linha) ou `.mina 1A` |
| Permissão | qualquer membro |
| Persistência | tabela `minado_games` (por grupo+usuário) |
| Economia | easy 50, médio 120, difícil 250 LunarCoins ao vencer |
| Testes | `TestMinadoNewAndReveal`, `TestMinadoParseCoord`, `TestMinadoWonWhenAllSafeRevealed` |

Casas vazias abrem em cadeia. Vitória grava recorde em `game_records`.

## 2. Akinator

| Item | Valor |
|---|---|
| Comandos | `.akinator`, `.resetaki` |
| Respostas | `1/sim`, `2/não`, `3/não sei` — com ou sem prefixo |
| Sessão | por grupo+usuário, TTL de 12 min |
| Base | 32 personagens e 24 perguntas (implementação própria, sem API) |
| Testes | `TestAkinatorFiltersByAnswer`, `TestAkinatorWrongGuessDropsCandidate` |

O bot escolhe a pergunta que mais divide os candidatos e desiste após 3 palpites
errados.

## 3. Gartic

| Item | Valor |
|---|---|
| Comandos | `.gartic 1/0`, `.gartic entrar`, `.gartic sair`, `.gartic iniciar`, `.gartic palavra`, `.gartic pular`, `.gartic pontos`, `.gartic ajuda`, `.garticrank` |
| Permissão | ativar/iniciar/pular: admin ou dono; demais: membros |
| Rodadas | `jogadores × 2` (mínimo 4), 150 s por rodada |
| Pontos | acertador +10, desenhista +5 |
| Persistência | `gartic_scores` (ranking por grupo) |
| Testes | `TestGarticMatchIgnoresAccentsAndCase`, `TestGarticStartRoundGivesDrawerAWord` |

A palavra secreta vai por mensagem privada ao desenhista. Ele desenha e manda a
foto no grupo; os outros chutam por texto. Não depende de canvas nem de web.

## 4. Proteções de grupo

Comandos: `.antiimg`, `.antiaudio`, `.antivideo`, `.antidoc`, `.antisticker`,
`.anticontato`, `.anticatalogo`, `.antiloc`, `.antilinkgp`, `.antilinkhard`
(todos `1/0`) e `.protecoes` para listar o estado.

| Recurso | Tipo detectado |
|---|---|
| `antiimg` | `ImageMessage` |
| `antiaudio` | `AudioMessage` |
| `antivideo` | `VideoMessage` |
| `antidoc` | `DocumentMessage` |
| `antisticker` | `StickerMessage` |
| `anticontato` | `ContactMessage` / `ContactsArrayMessage` |
| `anticatalogo` | `ProductMessage` |
| `antiloc` | `LocationMessage` / `LiveLocationMessage` |
| `antilinkgp` | convite `chat.whatsapp.com` |
| `antilinkhard` | qualquer link + advertência (`warns`) |

Administradores e o dono nunca são afetados. A mensagem só é apagada quando o
bot é admin do grupo. `antinotas` e `antifake` não foram registrados: o proto
atual do whatsmeow não expõe o campo PTV e não há sinal confiável de "conta
fake"; registrar comando inoperante contraria o requisito.

## 5. Cavalos e galos

| Cavalos | Galos |
|---|---|
| `.cavalos` / `.lojadecavalos` | `.galos` / `.lojadegalos` |
| `.comprarcavalo <id>` | `.comprargalo <id>` |
| `.estabulo` | `.galinheiro` |
| `.meucavalo <id>` | `.meugalo <id>` |
| `.treinarcavalo <id>` | `.treinargalo <id>` |
| `.alimentarcavalo <id>` | `.alimentargalo <id>` |
| `.vendercavalo <id>` | `.vendergalo <id>` |
| `.corridacavalo <id>` | `.competirgalo <id>` |
| `.animalrank` | `.animalrank` |

Preços: cavalos 800–6000, galos 600–3000. Treino custa 100, alimentar 50,
competição 100 (prêmio 300). `SpendCoins` é um `UPDATE ... WHERE coins >= ?`
atômico, então o saldo nunca fica negativo. Venda devolve 60% do valor.
Tabela `animals`; no máximo 5 animais de cada tipo por jogador.

## 6. Geração de imagem

| Item | Valor |
|---|---|
| Comandos | `.fotoia <descrição>`, `.fotoia2 <descrição>` |
| Modelos | `gemini-2.5-flash-image`, `gemini-3.1-flash-image` |
| Env | `GEMINI_API_KEY` (ou `API_GEMINI`) |
| Limite | prompt 3–500 caracteres, cooldown 60 s |
| Testes | `TestExtractGeminiImage`, `TestExtractGeminiImageNoImage` |

Envia `x-goog-api-key` por header (não na URL) e valida o host antes da
requisição. **Estado atual:** a chave em uso devolve 429 para o modelo de
imagem, então a geração real não pôde ser validada ponta a ponta; o parser e o
tratamento de erro estão cobertos por teste.

## 7. Provedores de IA

| Comando | Backend |
|---|---|
| `.deepseek <pergunta>` | TokenHarbor, `deepseek-v4.1-flash:free` |
| `.iaprov` | lista Gemini/Groq/TokenHarbor e os modelos configurados |

Env: `TOKENHARBOR_API_KEY`, `TOKENHARBOR_BASE_URL`, `TOKENHARBOR_MODELS`,
`IA_MODEL_DEEPSEEK` (opcional), `GROQ_API_KEY` (opcional, fallback de texto).
A cadeia de chat é Gemini (principal, com imagem) → Groq (fallback, somente
texto; `GROQ_API_KEY` opcional) → TokenHarbor (fallback, com imagem). Groq é
pulado quando a mensagem traz imagem — o modelo de texto do Groq não enxerga
mais nada, então a mensagem vai direto pro TokenHarbor. O modelo padrão do Groq
é `openai/gpt-oss-120b` (substituiu `llama-3.3-70b-versatile`, deprecado em
08/16/26). Os provedores Claude/GPT/Mistral/Codestral/Meta existem no catálogo do
TokenHarbor, mas exigem plano pago nesta conta; não foram registrados para não
criar entradas de menu que só retornam erro.

## 8. Não implementado nesta etapa

- **Logos/efeitos de texto**: não há API documentada e estável; gerar 40 estilos
  próprios exigiria fontes TTF e um pipeline de imagem que não existe no repo.
- **Wallpapers**: depende de uma fonte de imagens licenciada; não foi inventada.
- **Free Fire (`.ffperfil` etc.)**: sem API oficial/autorizada; consultas e
  "addlike" não foram automatizados.
- **`antinotas`/`antifake`**: falta sinal confiável no proto/estado atual.

## 9. Banco

Novas tabelas (criadas por `migrate()` em ambos os bancos):
`minado_games`, `animals`, `gartic_scores`, `game_records`.
Todas usam parâmetros vinculados (`?` → `$n` no Postgres via `rebind`).