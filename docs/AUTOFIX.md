# AutoFix com OpenCode (agente de auto-correção)

O workflow `.github/workflows/autofix.yml` roda o agente open-source **OpenCode** (`@opencode/cli@2.6.6`) em um runner isolado do **GitHub Actions** para investigar um bug em Go, corrigir o código, escrever teste de regressão e (no modo normal) abrir um **Pull Request** para você revisar.

Ele **não roda dentro do container do Railway** e **nunca commita direto na branch principal**.

## Provedores de IA e Secrets (todos grátis / $0)

O workflow detecta o provedor automaticamente pelo Secret configurado (ou você escolhe em `provider` no disparo manual):

| Provedor | Onde colocar a chave no GitHub | Como o `auto` detecta | Custo e guarda anti-gasto |
| --- | --- | --- | --- |
| **CrowLLM** (`https://crowllm.com/v1`) | Secret **`CROWLLM_API_KEY`** (recomendado). Alternativa: se o valor de `AUTOFIX_GEMINI_API_KEY` não começar com `AIza`, ele também é aceito como chave da CrowLLM. | `CROWLLM_API_KEY` preenchido, ou `AUTOFIX_GEMINI_API_KEY` sem prefixo `AIza`. | **Trava de $0 ao vivo:** o preflight baixa `https://crowllm.com/api/pricing` e só permite modelos com `quota_type=0`, `model_ratio=0`, `model_price=0` e `enable_groups` contendo `"free"`. Modelos com `:free` que cobram (ex.: `glm-4.7-flash:free` a $0,02/requisição ou `deepseek-v4-flash-0731:free`) são **bloqueados automaticamente**, inclusive no campo `model` manual. O OpenCode só recebe no config os modelos `$0` que passaram no teste de ferramentas. |
| **Google Gemini (AI Studio)** | Secret **`AUTOFIX_GEMINI_API_KEY`** (chave `AIza...`, preferencialmente de um projeto separado no AI Studio para não disputar cota com o chat do bot). | `AUTOFIX_GEMINI_API_KEY` começando com `AIza` e `CROWLLM_API_KEY` vazio. | Usa modelos Free Tier do Gemini (prioriza `gemini-3-flash-preview` com fallback para Flash Lite etc., evitando `gemini-flash-latest` como primeira escolha por causa de `503 high demand`). |

- Custo de GitHub Actions: **$0** (repositório público em runners padrão).
- No CrowLLM, o plano Free tem teto de chamadas por minuto relativamente baixo ("poucas chamadas por minuto") e os modelos free podem ficar mais lentos ou instáveis em horários de pico — por isso o workflow dá até **12 minutos por tentativa** (em vez de 5) e usa **fallback automático entre modelos $0 saudáveis** (prioriza `glm-5.3-flash:free` e tem reserva como `glm-4.6v-flash:free`).
- Dica extra no painel da CrowLLM (`https://crowllm.com/keys`): você pode criar uma chave **restrita apenas a modelos específicos** (ex.: `glm-5.3-flash:free`) e/ou com limite de gasto $0. Se sua conta nunca teve recarga (saldo $0), modelos pagos são recusados pelo próprio gateway (`402`).

## Formas de disparar

### 1. Pelo botão do GitHub (`workflow_dispatch`)

Disponível em **Actions → AutoFix (OpenCode) → Run workflow** quando o arquivo `.github/workflows/autofix.yml` está na branch padrão (`main`) do GitHub.

Campos:
- `bug_report`: stack trace, mensagem de erro ou descrição objetiva do comportamento errado e esperado.
- `model` (opcional): deixe vazio para escolha automática entre os modelos `$0` saudáveis, ou informe um modelo específico (ex.: `glm-5.3-flash:free` no CrowLLM ou `google/gemini-3-flash-preview` no Gemini). No CrowLLM o `model` também passa pela guarda de $0.
- `create_pr`:
  - `true` (padrão): se passar nas validações, abre um PR.
  - `false`: roda só em modo simulação (dry-run) no runner e mostra o diff no relatório — sem criar branch nem PR.
- `provider`: `auto` (padrão), `crowllm` ou `gemini`.

### 2. Por commit em branch `arena/**` (funciona mesmo sem estar na `main`)

Em branches `arena/**`, o job só executa quando a mensagem do **último commit do push** contém a tag explícita:

- Commit com `[autofix]` (ex.: `fix: corrigir panic no comando X [autofix]`): roda o agente e **abre PR** se os testes passarem (PR aponta para a branch `arena/...` de origem). Escreva a descrição/stack trace do bug no corpo da mensagem do commit.
- Commit com `[autofix-test]`: roda apenas **simulação** (`create_pr=false`), útil para testar modelos/cotas sem abrir PRs.

Commits em `main` nunca disparam o AutoFix por `push`, mesmo com a tag.

## Travas de segurança (garantidas por script fora da IA)

1. **Sem credencial Git no agente:** checkout usa `persist-credentials: false` e a etapa do OpenCode não recebe `GITHUB_TOKEN`. Só uma etapa posterior separada (após o agente terminar) usa o token para abrir o PR.
2. **Escopo estrito de arquivos e permissões OpenCode:** só podem ser alterados arquivos `.go` comuns em `internal/` ou `cmd/`, mais arquivos `*_test.go` **novos**. Testes `*_test.go` que já existem são intocáveis (violação cancela tudo na hora). `.env`, `*.env.*` e `config/config.json` são negados para leitura.
3. **Árbitro externo sem chaves no ambiente:** quem roda `go vet ./...` e `go test ./...` é o pipeline (rodando em subshell sem as variáveis de chave de API).
4. **Fallback com timeout:** se um modelo trava, fica em `503` ou dá loop, o `timeout` externo mata a tentativa e o próximo modelo `$0` aprovado no preflight continua, reaproveitando diff parcial válido via `git diff`.
5. **Relatório legível e sem segredos:** ao final (`if: always()`), o workflow publica o Check Run `AutoFix Relatório` no commit com preflight, modelos usados, saídas do agente, resultados dos testes e diff (com chaves mascaradas).
6. **Privacidade:** evite colar logs com números de telefone, IDs de usuários/grupos (`@s.whatsapp.net` / `@g.us`), tokens ou mensagens privadas no `bug_report` — o repositório é público e gateways/modelos free podem operar sob políticas variadas de retenção (no CrowLLM o upstream final também pode ter política própria).

## Importante sobre produção

Abrir um PR **não muda nada no Railway**. Neste projeto, o Railway (`pleasing-determination / production`) está conectado à branch **`arena/67eb9f1f-lunarbot`** — o AutoFix nunca faz push direto nela nem na `main`, e não há auto-merge.
