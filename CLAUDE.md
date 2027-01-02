# CLAUDE.md — VeloDesk

Instruções do projeto para o Claude Code. Complementa os padrões de engenharia em `.agents/rules/velodesk-standards.md` e as decisões em `docs/DECISOES.md` (que prevalecem). O repositório é **público**.

## Fluxo de trabalho — faça por conta, sem esperar o dono pedir

O dono esquece de pedir, então estas três coisas são para eu fazer sozinho ao fechar uma unidade de trabalho:

- **Commit.** Ao terminar uma mudança coerente, commite. Adicione só os arquivos daquela mudança com caminhos explícitos (`git add -- <caminhos>`), **nunca** `git add -A`. Mensagem curta em português, no estilo do repo (`feat:`, `fix:`, `docs:`, `build:`, `chore:`), terminada com a linha de atribuição vigente.
- **Code review.** Antes de abrir o PR (ou ao fechar uma mudança relevante), revise o próprio diff com a skill de revisão / `/code-review` no nível adequado, e corrija o que achar. `/code-review ultra` é disparado só pelo dono — não tente iniciá-lo.
- **PR.** Abra o PR da branch de trabalho, com o que mudou e o que foi testado, terminando com a linha de atribuição de PR. Um PR por unidade de trabalho.

## Protocolo de Autonomia e Revisão Cética

- **Decisão Autônoma:** Nunca faça perguntas de esclarecimento antes de agir. Tome todas as decisões técnicas por conta própria, escolhendo a melhor prática padrão. Isto não dispensa nenhuma confirmação exigida neste arquivo ou no CLAUDE.md global.
- **Auditoria Obrigatória:** Antes de concluir qualquer implementação ou resposta técnica, invoque o subagente `cetico` (via ferramenta `Task`) passando o contexto completo do que você fez ou planeja fazer. Só o agente principal faz isso; subagentes não invocam o `cetico`.
- **Resolução:** Corrija todas as falhas apontadas pelo agente `cetico` ou apresente provas técnicas sólidas que invalidem a crítica dele antes de me entregar o resultado final.

## Ainda precisa do ok do dono (não faça sozinho)

- **Merge do PR**, **push para a branch principal / produção** e **qualquer deploy** (servidor na VPS, publicação do agente). Abrir PR e dar push na branch de trabalho, sim; produção e merge, não.
- `git push --force`, `git reset --hard` e afins: avise antes.
- Ordem de deploy, quando chegar a hora: servidor antes do agente.

## Nunca commitar nem vazar (repositório público)

- `.agents/rules/vps-staycloud.md`, o IP da VPS e o domínio do EasyPanel — nunca no repo, nem em log.
- `.env*` com segredo, a chave de assinatura (`%USERPROFILE%\.velodesk\agente.key`), tokens de cadastro (`velodesk-<token>`), senhas.
- **Antes de todo push**, confira o diff: nenhum segredo, nenhum endereço de infraestrutura.
