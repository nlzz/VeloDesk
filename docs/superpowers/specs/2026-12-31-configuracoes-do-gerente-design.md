# Página de Configurações do gerente

> 2026-12-31. As decisões 1 a 6 são do dono do produto. As demais saíram de um debate entre dois agentes, um pelo uso diário e outro pela segurança, com réplica; onde discordaram, a escolha final está marcada como **desempate**. Depois, uma reunião simulada de dez agentes criticou o plano; o que ela mudou está marcado como **reunião**.

## Por quê

O gerente ajusta tudo num lugar só. Hoje os ajustes estão espalhados, vários só existem no servidor, ninguém consegue trocar uma senha, e bloquear um técnico não tira o acesso de quem já entrou.

## Os dois modelos de terminal

| | Empresa-cliente (`CLIENT_ON_DEMAND`) | Computadores da empresa (`CORPORATE_MANAGED`) |
| :--- | :--- | :--- |
| Quem acessa | Gerente e os técnicos vinculados | Gerente e TI interna |
| Monitoramento | Nunca | Gerente e auditor, numa fatia futura |
| Nesta página | Nome, suspensão, botão de suporte, técnicos | Só o botão de suporte |

Um computador não muda de modelo por tela nenhuma: é preciso cadastrá-lo de novo, nele próprio.

## Decisões

1. **Primeira versão:** empresas-clientes (renomear, suspender, botão), equipe (criar, papel, bloquear, senha), vínculo técnico e empresa, liberação do master. Ficam fora: logo e cor, avisos de chamado, remover computador, monitoramento.
2. **Quem vê:** o gerente sempre; o master só com liberação ativa. O master não escreve na equipe nem vincula técnicos a empresas (**reunião**), nem com liberação: criaria um acesso que sobrevive a ela. Revogar a liberação corta na hora os atendimentos dele.
3. **Senha provisória:** gerada pelo servidor em quatro blocos de quatro (`ABCD-EFGH-IJKL-MNOP`), mostrada uma vez com uma mensagem pronta para copiar, vale 72 horas, troca obrigatória. O servidor recusa tudo, menos `GET /auth/me` e a troca, enquanto ela não acontece.
4. **Bloqueio corta na hora**, inclusive o atendimento em andamento.
5. **Suspender** impede novos atendimentos, novos pedidos e novos links; o atendimento em andamento termina.
6. **"Quem pode chamar" e "Liberar o suporte master"** mudam para Configurações. Criar empresa em "Conectar computador" continua.
7. **Papéis:** o gerente cadastra técnico, TI interna, auditor e outro gerente.
8. **Senha esquecida:** gerente redefine a da equipe. A de um gerente é redefinida por outro gerente ou, **desempate**, pelo master no Painel Master, só quando a empresa não tem outro gerente em condições de ajudar, isto é, ativo e que já fez o primeiro acesso (**reunião**); grava antes na auditoria da empresa e, sem registro, não redefine. A do master só pelo comando `velodesk-server reset-master-password <e-mail>` no servidor.
9. **Empresa nova nasce sem técnico**, com o aviso "Sem técnico: só o gerente vê os chamados desta empresa" na lista e no fim do atalho. Há "Marcar todas" na escolha das empresas de um técnico.
10. **Quem está no computador não lê "suspensa":** só o botão some. O técnico autorizado lê "O atendimento a esta empresa está suspenso"; os demais recebem a resposta genérica de sempre.
11. **Senha nova:** no mínimo 15 caracteres, sem regra de composição nem troca periódica, diferente da atual. [NIST SP 800-63B-4](https://pages.nist.gov/800-63-4/sp800-63b.html) pede 15 quando a senha é o único fator. Senhas em uso continuam valendo. Trocar a própria senha encerra os outros logins e o atendimento em andamento.
12. **Validade do login:** o usuário é lido do banco a cada requisição e a cada pedido de acesso, e um inteiro `token_version` é comparado com o do token. Bloquear, trocar papel e trocar senha sobem a versão. Banco fora do ar responde 503, não 401.
13. **Proteção contra trancar a empresa:** ninguém altera o próprio status, papel ou senha provisória. A mudança trava as linhas de quem age e de quem é alterado e exige que o autor ainda seja gerente ativo, com o login atual: dois gerentes não conseguem se bloquear ao mesmo tempo (**reunião**).
14. **Desmarcar uma empresa** vale para o próximo atendimento, como a suspensão. Sair do papel de técnico apaga os vínculos.
15. **E-mail é único no sistema inteiro**, sem diferenciar maiúsculas: o login sem endereço da empresa precisa cair sempre na mesma conta.
16. **`/admin/users` cria só master ou o primeiro gerente** de uma empresa sem gerente ativo, com registro na auditoria dela.
17. **Saem `/ws/hub`, `RealtimeHub` e `ticket_token`:** nada os usa, e cada um seria mais um acesso para cortar.

18. **Registro antes da mudança (reunião):** criar, trocar papel, redefinir senha e desbloquear só acontecem depois de registrados. Bloquear corta primeiro e avisa se o registro falhar. Os eventos guardam o nome de quem fez e de quem sofreu a mudança.
19. **Confirmar o que corta (reunião):** bloquear, trocar papel, redefinir senha e suspender pedem confirmação com o nome e a consequência.
20. **Erro não é logout (reunião):** o painel só sai no 401 do login atual. Outro erro mostra "Tentar de novo".

## Fora desta entrega

Pela reunião: lista dos computadores internos (vem com o monitoramento), quem fez o quê na tela de auditoria, texto próprio na janela do cliente quando o botão some, selo "Suspensa" no computador, remover computador trocado.

Segundo fator, lista de senhas comuns (o NIST a pede) e limite de login por conta. Rever os dois primeiros antes de vender para terceiros.
