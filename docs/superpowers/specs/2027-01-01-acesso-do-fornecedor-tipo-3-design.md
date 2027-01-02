# Tipo 3 — o acesso do fornecedor (RMM) às empresas clientes

> 2027-01-01. **Aprovado pelo dono em 2027-01-02.** (Vira plano próprio quando chegar a vez, depois das entregas 1, 2 e 3; a parte jurídica depende do advogado da empresa.) É o "tipo 3" do [desenho de supervisão](2027-01-01-supervisao-terminais-corporativos-design.md): você, o dono da plataforma (`PLATFORM_PROVIDER`), acessando por RMM as máquinas das empresas que contratam você — o que hoje você faz pelo AnyDesk. Decidido por você: silencioso (sem código por sessão) e **sem aviso na tela**. Este documento desenha isso sem virar porta dos fundos, conferido no código e com um levantamento de normas de RMM e da LGPD (fontes no registro da sessão).

## Por quê

Você já acessa os terminais de algumas empresas pelo AnyDesk, com o aval delas; elas preferem pagar a sua ferramenta a bancar a licença. O tipo 3 traz isso para dentro do VeloDesk: acesso permanente, sem pedir um código a cada vez, para você atender essas empresas.

A diferença para os outros dois tipos importa e decide o desenho:

- **Tipo 1** é a empresa de suporte acessando o **cliente** dela: com código por atendimento.
- **Tipo 2** é a empresa vigiando os **próprios** funcionários: você decidiu sem aviso na tela, amparado no contrato e nas reuniões com essas mesmas pessoas.
- **Tipo 3 é você, de fora, entrando e controlando a máquina de uma empresa cliente.** Perante a LGPD, você é o **operador** e a empresa é a **controladora** (art. 5): você só age sob a instrução dela (art. 39), e responde **solidariamente** se agir fora disso (art. 42, §1º, I). Por isso, aqui, a autorização tem de partir da empresa e o acesso precisa ser visível **para ela** — é o que o levantamento de RMM e a LGPD apontam. No tipo 3 essa visibilidade é o **painel da empresa** (sessões ativas e histórico), não um aviso na tela do funcionário (ver a decisão abaixo).

## O esqueleto já existe: o break-glass

O código de hoje já tem quase tudo, e de forma defensável (`server/internal/signaling/device.go`, `deviceForProvider`):

- a empresa (o `COMPANY_ADMIN`) concede a liberação no painel (`GrantSection`), com escopo e motivo;
- a liberação tem prazo (hoje até 4 h) e pode ser revogada, e **revogar corta na hora, mesmo numa sessão aberta** (`CutUser`);
- cada acesso grava um evento imutável `PROVIDER_BREAK_GLASS_ACCESS` com quem, papel, terminal e IP.

Isto já cobre o registro (LGPD art. 37), a instrução da empresa (art. 39) e a revogabilidade. O tipo 3 é esse esqueleto com **uma autorização que dura**, no lugar das 4 horas, mais a **visibilidade pela empresa** (painel de sessões ativas e histórico).

## O desenho

1. **Autorização permanente, ligada pela empresa.** Um escopo novo de liberação, `PROVIDER_STANDING`, que **nasce desligado**. Só o `COMPANY_ADMIN` liga, com um **aceite afirmativo e registrado** (quem aceitou, quando, qual versão do contrato) — não um risco pré-marcado nem um botão seu. **Você nunca liga sozinho**, e, uma vez revogado, só volta com um novo aceite da empresa. Tem **validade e renovação** (não é "para sempre"), para voltar de tempos em tempos à mão da empresa. Reaproveita `BreakGlassGrant` e a tela de concessão.

2. **Silencioso = sem código por sessão.** Enquanto essa autorização está ligada, você entra sem pedir o código do terminal. É o padrão de todo RMM (AnyDesk, TeamViewer, agente persistente autenticado, não código por sessão).

3. **Sem aviso na tela (decidido por você em 2027-01-01).** Nada aparece na tela durante o acesso, como no tipo 2. É o que AnyDesk e TeamViewer fazem no acesso não assistido (a documentação deles não descreve aviso por sessão). Como nada mostra na tela, **toda a transparência passa a viver do lado da empresa** (item 5): ela ligou, ela vê as sessões ao vivo e o histórico, e ela corta. Por isso essa visibilidade deixa de ser recomendação e vira **obrigatória** — é o que, sem o aviso, separa fornecedor contratado de porta dos fundos. É a escolha de maior risco do desenho e a que o advogado mais precisa validar (operador sob instrução da empresa, art. 39; risco solidário, art. 42, §1º, I).

4. **Tudo auditável.** Cada acesso e cada ação (ver a tela, assumir o controle, mover/baixar arquivo) na cadeia que não se apaga, com quem, papel, ação, terminal, **IP e hora de origem** — o `PROVIDER_BREAK_GLASS_ACCESS` já grava isso; estende-se às ferramentas novas. **Geolocalização por cidade fica fora da v1:** o IP e a hora já identificam a origem, e cidade exigiria uma base extra; se um dia for preciso, com uma base local embutida, sem mandar IP para fora (minimização, art. 6).

5. **A empresa vê e corta.** Um painel para o `COMPANY_ADMIN` com as **sessões ativas agora** e o **histórico** (quem, quando, de onde, quanto tempo), e o botão de **revogar** — global e por computador —, com efeito imediato mesmo numa sessão aberta (`CutUser`). **Como não há aviso na tela, este painel é a única transparência que resta: ele é obrigatório, não opcional nem adiável para a v2.** É o que mantém você como fornecedor contratado e não como dono de uma porta dos fundos.

6. **Escopo por empresa.** O acesso do provedor já é escopado por empresa (tenant) e auditado. **RBAC por pessoa** (qual técnico seu alcança qual empresa) fica para a v2.

7. **Múltiplos monitores.** A tela ao vivo precisa de todos os monitores, um de cada vez ou lado a lado. Hoje a captura pega só o principal (`agent/src/capture/mod.rs`); é o mesmo trabalho novo do tipo 2.

**As ferramentas dentro do acesso** (ver, controlar, digitar texto, enviar/mover arquivo) são as mesmas das entregas 4 e 6; o tipo 3 só muda como o acesso é autorizado e mostrado, não o que se faz depois de dentro.

## As três decisões que são suas

1. **Acesso permanente: decidido — sim, silencioso** (no lugar do break-glass de 4 h). O que fica a cargo do advogado é o que o torna legítimo: o contrato/DPA controlador-operador, porque o acesso que dura aumenta o risco solidário do art. 42 se algum dia rodar fora da instrução da empresa. É o ponto mais importante para o jurídico.
2. **Aviso na tela: decidido — nada na tela.** Em troca, a visibilidade da empresa (item 5) vira obrigatória e passa a ser o que sustenta a legitimidade do acesso.
3. **Quem segura a chave:** confirmado no desenho — nasce desligado, só a empresa liga, com validade e revogação imediata, e você nunca religa sem novo aceite dela.

## O que o advogado da empresa precisa validar

- O **contrato/DPA controlador-operador** com as cláusulas que a LGPD pede (finalidade, instruções, segurança, suboperador, término, eliminação, responsabilidade solidária — art. 42).
- A **base legal** do tratamento dos dados dos funcionários nessas máquinas e o dever de informá-los.
- Se o **modo silencioso** (sem código e, se for o caso, sem aviso na tela) atende à transparência quando a empresa autorizou.
- O **risco penal** de acesso sem autorização, caso falte o aceite da empresa — fora da LGPD.

## Não fazer na v1

- Acesso **sem o aceite registrado da empresa**, ou que você consiga ligar sozinho.
- Acesso **permanente infinito**: tem validade e renovação pela empresa.
- **Geolocalização por cidade**, gravação de vídeo da sessão e **RBAC por técnico** — ficam para a v2.
- Disfarçar o programa de outro, impedir a remoção, ou esconder dos administradores da máquina e da empresa que ele existe — a invisibilidade aqui é não ter aviso na tela durante a sessão, **não** enganar sobre o que o programa é nem esconder da empresa que o acesso aconteceu (isso fica no painel e na auditoria).

## Riscos

- **Silencioso sem aviso é a maior exposição, e foi a escolha.** Sem nada na tela, a defesa da empresa depende inteira do contrato, do aceite registrado e do painel de visibilidade; é o ponto que o advogado precisa validar antes do primeiro cliente.
- **Responsabilidade solidária (art. 42).** Um acesso fora do que a empresa autorizou equipara você à controladora. A autorização registrada e a revogação que corta de fato são o que seguram isso.
- **A auditoria de hoje grava menos do que este desenho promete:** o `PROVIDER_BREAK_GLASS_ACCESS` não guarda `role` nem `ip` (`device.go`, `middleware.go`), e o login do provedor não é auditado (`auth.go`). Fechar isso é parte de construir o tipo 3, não opcional.

## Onde encaixa

Depois das entregas 1, 2 e 3 (o tipo 3 depende do serviço com a conta do sistema, que permite o acesso na tela de login e sem ninguém na frente). Vira plano próprio quando chegar a vez.
