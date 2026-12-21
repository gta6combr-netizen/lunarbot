# Testes e simulação segura

## Executar o harness de comandos

O harness é somente de teste (não adiciona um comando de produção nem conecta o bot):

```sh
go test ./internal/commands -run 'Simulation' -v
```

Para executar toda a suíte do repositório:

```sh
go test ./...
```

`TestSafeCommandSimulation` percorre uma allowlist explícita de handlers e imprime um resumo com a quantidade de handlers simulados e os nomes dos registrados que ficaram sem execução. O mesmo comando pode ser chamado com alias quando isso também é coberto pelo cenário.

## Limites de segurança

- `BotAPI` é substituída por um mock: respostas, mensagens, imagens, reações, moderação e reinício são apenas registrados em memória; nada é enviado ao WhatsApp.
- `Raw()` retorna `nil`. Chamadas externas de IA/voz e consulta de grupo são desativadas no mock; o cliente HTTP compartilhado usa um transporte que sempre falha. As chamadas diretas a clientes HTTP, `net.Dial` ou subprocessos continuam fora da allowlist.
- `DATABASE_URL` é sobrescrita para vazio pelo teste; o SQLite é criado em `t.TempDir()` e descartado ao final. Configuração e credenciais reais não são carregadas.
- Os cenários exercitam handlers aprovados, inclusive estado econômico e algumas configurações de grupo, somente sobre essa base efêmera. Mídia de saída é gerada em memória e capturada pelo mock.
- A allowlist é intencionalmente restrita e revisada manualmente. Handlers que fazem HTTP direto, subprocessos, operações `Raw()` do WhatsApp, timers/goroutines, broadcasts, downloads ou ações destrutivas não são executados pelo harness. Uma nova entrada exige revisar o caminho inteiro do handler antes de adicioná-la.

O resumo de cobertura refere-se a handlers registrados, não a aliases nem a todos os ramos de cada handler. Os nomes listados como não executados precisam de testes isolados/mocks próprios antes de serem simulados. A ausência de falha nesta suíte não prova que esses comandos estejam corretos.
