# AutoFix com OpenCode (agente de auto-correção)

O workflow `.github/workflows/autofix.yml` roda o agente open-source **OpenCode** (`@opencode/cli`, versão fixada) em um runner isolado do **GitHub Actions** para investigar um bug em Go, corrigir o código, escrever teste de regressão e abrir um **Pull Request** para você revisar.

Ele **não roda dentro do container do Railway** e **nunca commita direto na branch principal**.

## Pré-requisito

O Secret `AUTOFIX_GEMINI_API_KEY` precisa existir em **Settings → Secrets and variables → Actions** do repositório (chave de uma Gemini API Free Tier criada preferencialmente em um projeto separado no Google AI Studio, para não disputar cota com o chat do bot).

- Custo de GitHub Actions: **$0** (repositório público com runners padrão).
- Custo do modelo: usa candidatos do **Gemini Free Tier** que passarem num teste rápido de tool-calling no preflight (ordem padrão prioriza `gemini-3-flash-preview`, com fallback para outros Flash disponíveis como `gemini-3.5-flash-lite`).

## Formas de disparar

### 1. Pelo botão do GitHub (`workflow_dispatch`)

Disponível em **Actions → AutoFix (OpenCode) → Run workflow** depois que o arquivo `.github/workflows/autofix.yml` estiver na branch padrão (`main`) do GitHub.

Campos:
- `bug_report`: stack trace, mensagem de erro ou descrição objetiva do comportamento errado e esperado.
- `model` (opcional): deixe vazio para o preflight escolher automaticamente os modelos gratuitos que estiverem saudáveis na sua chave, ou informe um modelo específico (ex.: `google/gemini-3-flash-preview`).
- `create_pr`:
  - `true` (padrão): se passar nas validações, abre um PR apontando para a branch selecionada.
  - `false`: roda só em modo simulação (dry-run) no runner e mostra o diff no resumo — sem criar branch nem PR.

### 2. Por commit em branch `arena/**` (funciona mesmo antes do workflow chegar na `main`)

Em branches `arena/**`, o job só executa quando a mensagem do **último commit do push** contém a tag explícita:

- Commit com `[autofix]` (ex.: `fix: .autofix corrigir panic no download [autofix]`): roda o agente e **abre PR** se os testes passarem (PR aponta para a branch `arena/...` de origem). Escreva a descrição/stack trace do bug no corpo da mensagem do commit.
- Commit com `[autofix-test]`: roda apenas **simulação** (`create_pr=false`), útil para testar modelos/cotas sem abrir PRs.

Commits em `main` ou `production` nunca disparam o AutoFix por `push`, mesmo que a mensagem tenha a tag.

## Travas de segurança (garantidas por script fora da IA)

1. **Sem Git no container do agente:** checkout usa `persist-credentials: false` e a etapa do OpenCode não recebe `GITHUB_TOKEN`. Só uma etapa posterior separada (que roda depois do agente terminar) usa o token para abrir o PR.
2. **Escopo estrito de arquivos:** só são permitidas mudanças em arquivos `.go` (não testes existentes) dentro de `internal/` ou `cmd/`, mais arquivos `*_test.go` **novos**. Qualquer alteração em `.github/`, `Dockerfile`, `go.mod`, `go.sum`, `config/`, `start.sh` ou modificação de arquivos `*_test.go` existentes cancela tudo imediatamente.
3. **Árbitro externo:** quem roda `go vet ./...` e `go test ./...` é o pipeline (sem expor chaves de API aos testes). Se falhar, não abre PR.
4. **Timeout por modelo:** se um modelo entra em loop ou fica instável (HTTP 503), a tentativa tem tempo máximo e o próximo modelo validado no preflight assume a próxima tentativa, herdando o que já estiver correto no diretório.
5. **Privacidade:** evite colar logs contendo números de telefone, IDs de usuários/grupos (`@s.whatsapp.net` / `@g.us`), tokens ou mensagens privadas no `bug_report`, pois PRs e relatórios em repositório público são públicos e o Free Tier do Gemini pode usar dados para melhoria dos modelos.

## Importante sobre produção

Abrir um PR **não muda nada no Railway**. O deploy em produção só acontece se você fizer o merge do PR para a branch que o Railway está conectado a fazer deploy (normalmente `main`).
