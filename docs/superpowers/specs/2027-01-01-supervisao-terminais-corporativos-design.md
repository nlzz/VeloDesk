# Supervisão dos terminais da própria empresa

> 2027-01-01. **Aprovado pelo dono do produto em 2027-01-01.** (Tipo 2 completo; o tipo 3 terá desenho próprio; a parte jurídica depende do advogado da empresa.) Vira plano quando chegar a vez, depois das entregas 1, 2 e 3. Pedido do dono, em várias mensagens: nos computadores que são da própria empresa, registrar o mau uso para notificar com prova, guardar imagem, deixar o gerente ver a tela ao vivo, assumir o controle quando alguém estiver "fazendo algo de muito errado" e entrar por acesso remoto silencioso, sem o funcionário liberar a cada vez, porque ele assinou no contrato que consente na vigilância do terminal. Complementa o [desenho de presença e funções remotas](2026-12-31-presenca-e-funcoes-remotas-design.md) e é a fatia 4 de `docs/DECISOES.md`. As decisões abaixo, conferidas no código, valem depois da aprovação.

## Por quê

A empresa é dona dos computadores e, no contrato que o funcionário assinou, está previsto que o terminal é vigiado. Hoje essa conferência é manual ("muito a manivela"): alguém olha a máquina de vez em quando. O gerente quer três coisas que faltam:

1. **Saber** quando um terminal é usado para jogar ou ver YouTube no horário de trabalho.
2. **Provar**, para notificar o funcionário sem discussão sobre o que aconteceu.
3. **Agir na hora**, vendo a tela e, se for grave, assumindo o computador — sem depender de alguém na frente dele para liberar.

É o modelo que a arquitetura já chama de `CORPORATE_MANAGED` (Fluxo 2): supervisão consentida e prevista em contrato, não vigilância escondida.

## Os três tipos de acesso (o sistema todo)

Para não confundir, o sistema tem três tipos de acesso. Este documento detalha o tipo 2.

1. **Empresa que presta serviço a clientes** (`CLIENT_ON_DEMAND` + `SUPPORT_AGENT`). O funcionário da empresa de suporte acessa a máquina do **cliente** dela, sempre com autorização e **código por atendimento**, como é hoje. Nada aqui muda isso.
2. **A própria empresa nos seus terminais** (`CORPORATE_MANAGED` + `COMPANY_ADMIN`). A gerência monitora os próprios computadores e os funcionários: que programa usam, que site acessam, **que arquivo movem, o que sobe e o que baixa**, a tela em tempo real, e pode assumir o controle. É o tipo detalhado abaixo.
3. **Você (o dono / `PLATFORM_PROVIDER`)**, nas empresas que marcar como suas clientes: as mesmas ferramentas de acesso remoto que o gerente tem nas máquinas da empresa dele. **Tudo auditável.**

### O que os tipos 2 e 3 ampliam em relação ao código de hoje

- **Tipo 2 — arquivos.** Registrar arquivo movido, subida e descida é mais do que janela e site. Subir/baixar por navegador esbarra no mesmo limite do título/endereço (só o domínio, não o conteúdo); mover ou copiar arquivo exige acompanhar o sistema de arquivos (diário USN ou um driver), o que tem custo e precisa não capturar o conteúdo nem arquivo pessoal. **Dá para fazer, mas confirmo a viabilidade antes de prometer**, e o advogado valida, porque arquivo revela mais do que site.
- **Tipo 3 — o seu acesso.** Hoje o provedor (você) só entra numa empresa com uma **liberação que o gerente dela concede** (break-glass, até 4 h) **e** com o código do terminal (`server/internal/signaling/device.go`, `deviceForProvider`). Você está pedindo acesso mais amplo, do jeito do gerente, nas empresas que marcar. É o ponto de **governança mais sensível** do sistema — o operador da plataforma se dando acesso às máquinas de terceiros. A trava que você nomeou, **tudo auditável**, é a certa. **Decidido em 2027-01-01: silencioso, como o do gerente** (sem código por terminal). Para não virar porta dos fundos, a base precisa ser a **autorização da empresa-cliente registrada no sistema** — o contrato dela com você, aceito ali dentro —, cada acesso vai para a cadeia que não se apaga, e a empresa **consegue ver** que você tem esse acesso. O que eu não ajudo a construir: acesso silencioso a uma empresa que não autorizou isso, ou que não consegue enxergar que ele existe. O tipo 3 merece desenho próprio; aqui fica só registrado.

## A trava de legitimidade (não muda nunca)

Tudo aqui vale **só** para o terminal que é da própria empresa (`CORPORATE_MANAGED`). O computador de cliente (`CLIENT_ON_DEMAND`) **nunca** é registrado nem acessado assim: para ele continua valendo o código por atendimento. O servidor separa os dois pelo perfil, que ele guarda e o agente não escolhe (`server/internal/signaling/device.go:83-99`).

- **Nasce desligado.** Nenhuma empresa supervisiona nada até o gerente ligar em Configurações.
- **O consentimento é o contrato,** ligado uma vez pelo gerente, não o clique do funcionário a cada vez.
- **A ciência fica registrada, não na tela.** O dono decidiu, em 2027-01-01 — reuniões com os funcionários já feitas —, que **não há indicador na bandeja** nem aviso durante o acesso. A transparência passa a viver fora da tela: no contrato assinado, nas reuniões e na ciência individual com data que o servidor guarda. O gerente registra em Configurações a referência ao contrato/política e a data dos comunicados; é essa a prova de que o funcionário foi avisado, no lugar de um sinal na tela.
- **A auditoria diz quem fez o quê:** cada ligar/desligar da supervisão, cada acesso à tela, cada controle assumido, cada consulta a uma ocorrência e cada notificação impressa entram na cadeia `audit_events`, que ninguém altera nem apaga (`docs/DECISOES.md`, decisão 7), dizendo quem, quando e de onde (IP).
- **O suporte a clientes não vê nada disto.** `SUPPORT_AGENT` recebe 403 em tudo que é corporativo; a barreira já existe (`HandleMonitoringReserved`, `server/internal/api/router.go`).

## Posição, legitimidade e limites (para os autos)

Este recurso — supervisão silenciosa, com imagem, tela ao vivo e controle — **está sendo desenhado como foi pedido, não recusado.** Ele é legítimo porque, e enquanto, valer tudo isto ao mesmo tempo:

- os computadores são da própria empresa;
- o funcionário consentiu: está no contrato que assinou e foi tratado nas reuniões;
- vale só para a força de trabalho da empresa, no terminal dela (`CORPORATE_MANAGED`), nunca no de um cliente nem no de um particular;
- a empresa guarda a prova de que avisou (contrato + reuniões + ciência registrada), e a auditoria diz quem acessou quem e de onde.

O que fica **a cargo do advogado da empresa**, e não é recusa do programa nem minha: a base legal, a retirada do indicador da tela, a imagem como prova e o uso numa demissão. Eu sinalizo o risco; a decisão é da empresa.

O que o produto **não** deve virar, porque aí sai da base que o legitima:

- vigiar quem **não** consentiu, ou uma máquina que **não** é da empresa;
- disfarçar o VeloDesk de outro programa, impedir a remoção ou esconder dos administradores da máquina que ele existe — aqui "silencioso" é não ter sinal na tela, não enganar sobre o que o programa é;
- registrar teclas digitadas, senhas, ou o conteúdo de conversas, e-mails e contas pessoais;
- mirar uma pessoa específica, fora de uma regra escrita e igual para todos.

Se em algum momento uma resposta sobre este tema foi travada por um filtro automático de segurança, isso é do filtro, não uma recusa do recurso: o recurso legítimo é o que está desenhado neste documento.

## Auditoria total e controle de quem faz o quê

O princípio que você deu: **cada passo no programa é rastreável, e você define quem pode o quê.** Vale para os três tipos de acesso.

- **Cada ação vira registro** na cadeia que não se apaga (`audit_events`, já existe, encadeada com HMAC): quem fez (usuário e papel), o que fez (viu a tela, assumiu o controle, moveu/subiu/baixou arquivo, abriu uma ocorrência, imprimiu notificação), em qual computador, **de qual máquina e IP partiu**, e quando. O IP já é gravado hoje nas sessões (`recordStart`); falta estender o mesmo às ferramentas novas.
- **Geolocalização:** de onde o acesso partiu, ao lado do IP. Recomendo **cidade/região a partir do IP, com uma base local embutida** (estilo GeoLite2), para **não** mandar o IP de ninguém a um serviço de fora. É aproximada (cidade, não endereço). Localização exata por GPS dependeria de o navegador pedir permissão a cada acesso e não é confiável para trilha — fica fora da auditoria.
- **Você define quem pode o quê.** Os papéis já existem; o desenho assume que você configura, por usuário e por empresa, quem vê, quem controla, quem monitora e a quais empresas tem acesso. A responsabilidade por essa configuração é sua, como você disse.
- **A empresa vê o que foi feito nela.** Cada empresa lê a própria trilha — inclusive os acessos do tipo 3. É isso que mantém o acesso do fornecedor honesto, no lugar do sinal na tela.

## Parte A — Registro de uso (vigilância passiva)

O agente, só em terminal corporativo e só com a supervisão ligada, compara a cada poucos segundos a janela da frente com a lista do gerente. **O que não bate na lista é descartado no próprio computador e nunca sai dele.** Assim não se monta um histórico de navegação da pessoa (evita coletar demais e virar prova de jornada contra a empresa — o TRT-18 usou login/logout para dar hora extra).

- **Detecção de janela:** `GetForegroundWindow` + `QueryFullProcessImageNameW` (caminho do programa) + `GetWindowText` (título). O motor já usa parte disso em `has_person` (`agent/src/privacy/window.rs`).
- **YouTube:** navegador conhecido na frente e título terminando em " - YouTube". **Conferido neste PC em 01/01:** Chrome e Edge mostram "... - YouTube" no título da janela **mesmo em aba anônima**. O título indica, não prova o domínio; a notificação diz "título exibido na janela", não "acessou o site".
- **Jogo:** caminho com `\steamapps\common\` ou `\XboxGames\`, mais a lista de executáveis que a empresa acrescenta. Tela cheia **não** serve de critério (Direct3D 12 não tem modo exclusivo).
- **Ociosidade (injustiça do vídeo parado):** a cada episódio guardam-se **dois números** — tempo com a janela na frente e tempo com mouse/teclado (`GetLastInputInfo`). Vídeo parece ocioso ao Windows; por isso o limite usa o tempo na frente, e a notificação mostra os dois. Tela bloqueada e período de acesso remoto **não** contam.
- **Ocorrência:** ao passar do limite de minutos do dia, nasce a ocorrência (programa, título, início, fim, tempo na frente, tempo com uso, usuário do Windows, computador, versão da regra) e o funcionário **é avisado na tela naquele instante** ("este uso foi registrado").
- **Ciência:** na primeira vez, o funcionário lê a regra e clica em "Entendi"; o servidor guarda usuário, data e versão, e **só conta uso depois disso**. Reaproveita o botão "Entendi" que já existe (`window.rs`, `welcome`). Repete quando a regra muda.

## Parte B — Acesso supervisionado silencioso (ver e controlar)

No terminal corporativo com a supervisão ligada, o gerente (`COMPANY_ADMIN`) e, se a política permitir, a TI interna (`INTERNAL_IT_SUPPORT`) entram **sem o código por atendimento**. A autorização é o contrato, registrada na política assinada da empresa. A RBAC para isso já existe: `deviceForUser` libera esses papéis em terminal `CORPORATE_MANAGED` (`server/internal/signaling/device.go:122-145`).

- **Ver a tela ao vivo:** o mesmo vídeo do atendimento comum, já pronto e provado (captura DXGI + H.264). O que muda é só a aprovação: em vez de esperar o código, o agente aprova sozinho porque a política manda.
- **Múltiplos monitores (requisito):** hoje a captura pega **só o monitor principal** (`agent/src/capture/mod.rs`, limite já assumido). A supervisão e a tela ao vivo precisam de **todos os monitores** — um de cada vez, com o gerente escolhendo, ou lado a lado. É trabalho novo de captura, para as duas partes (ver ao vivo e a imagem da ocorrência).
- **Assumir o controle:** o mesmo canal de mouse e teclado do atendimento (`velodesk-input`, já ordenado e com reenvio). A preempção local de 3 s (`agent/src/privacy/lockout.rs`) continua: se a pessoa mexe no mouse, o comando remoto dá passagem, para os dois não brigarem.
- **Silencioso = sem o clique da pessoa.** Nada aparece na tela durante o acesso (decisão do dono, abaixo); o que sustenta a transparência é o contrato, as reuniões, a ciência registrada e a auditoria.
- **O que o agente precisa ganhar:** quando chega um `incoming_connection` e o terminal é corporativo com política válida, aprovar sem mostrar a pergunta nem pedir código (`agent/src/privacy/consent.rs`, hoje `approve` exige código; `signaling/client.rs:357`).

### Silencioso de verdade (decidido pelo dono em 2027-01-01)

Durante o acesso, **nada aparece** na tela do funcionário: sem moldura, sem aviso no topo e **sem indicador na bandeja**. O dono decidiu assim porque as reuniões com os funcionários já foram feitas e o contrato já prevê a vigilância.

Isto **sobrepõe de propósito** duas regras do projeto: a moldura e o aviso obrigatórios na sessão remota ativa (ARQUITETURA, Fluxo 2; desenho de presença, decisão 16) e a "Transparência Permanente" do módulo 5. Quando este desenho virar plano, essas partes da arquitetura e do módulo 5 são reescritas, e entra uma decisão nova em `docs/DECISOES.md`: no terminal corporativo a transparência é pelo contrato e pela reunião, registrada no sistema, não por um sinal na tela. A prova de ciência (acima) é o que substitui o indicador. É o ponto que o advogado da empresa mais precisa validar (abaixo).

## Imagem como prova

Você pediu imagem. Duas peças:

1. **Imagem da ocorrência (vigilância passiva):** ao passar do limite, **uma** imagem, nunca periódica. O ideal é recortar só a janela do programa fora da regra; a captura de hoje pega o monitor inteiro (`agent/src/capture/mod.rs`), e recortar pelo retângulo da janela leva junto o que estiver por cima (um aviso de WhatsApp, por exemplo). Por isso: recorta a janela, confere que ela continua na frente antes e depois, e, se não der, guarda "imagem indisponível" e só o registro.
2. **Tela ao vivo (acesso do gerente):** já coberta pela Parte B.

**Cuidado que o próprio produto se impõe:** o módulo 5 hoje proíbe "prints ocultos e periódicos". Imagem por regra, anunciada ao funcionário na hora, não é oculta nem periódica, mas precisa ser escrita assim no módulo 5. E a imagem de navegador pode pegar conversa ou conta pessoal e **estragar a prova** (TST anulou print de WhatsApp visto no computador da empresa). Recomendação: imagem **só para jogo**, nunca para navegador, na primeira versão.

## O que o advogado da empresa precisa validar

Li notícias das decisões, não os acórdãos; o levantamento completo com fontes está no registro da sessão.

- **Base legal** da supervisão (legítimo interesse, execução de contrato ou exercício de direito), com teste de balanceamento e, por ser alto risco, relatório de impacto (RIPD). A ANPD já considerou **excessivo** um software com webcam + tudo que se digita, mesmo avisado em contrato (Guia de Legítimo Interesse, exemplo 7). O nosso é bem mais leve (sem teclas, sem câmera, sem gravação contínua), mas "avisei em contrato" **não** legitima coleta excessiva sozinho.
- **Acesso silencioso, sem indicador, e imagem:** é o ponto mais sensível. Tirando o sinal na tela, a defesa da empresa passa a depender inteira do contrato, das reuniões e da ciência registrada. O levantamento achou um caso (TRT-15) em que prova de **programa espião** pesou contra a empresa. O advogado precisa dizer se o contrato atual basta, o que diz a convenção coletiva, e se pode haver imagem, de quê e com qual corte. **Não achei decisão** sobre esse desenho exato: para **notificar** serve; para **demitir**, é decisão dele.
- **Gradação e prazo:** as decisões que caíram (TRT-9, filmes; TRT-2, jogo no celular) caíram por falta de repetição, punição gradual ou tratamento igual. O programa mostra fatos e datas; quem decide punição é uma pessoa, nunca o sistema.
- **Dois prazos de guarda:** um curto para a atividade, um maior só para a ocorrência que virou notificação. Os números são do advogado (a LGPD não fixa; a ação trabalhista prescreve em 5 anos).

## Onde encaixa nas entregas

Segue a ordem já aprovada no desenho de presença. A supervisão **não** vem antes das entregas 1, 2 e 3 (ela depende do serviço com a conta do sistema da entrega 2, que é o que vê a tela bloqueada e a de login e o que permite o acesso silencioso de verdade).

- **Entrega 2 (em prova agora):** acesso com a conta do sistema. Base de tudo aqui.
- **Entrega 4-S (esta, parte A):** registro de uso, ciência, ocorrência, notificação. Sem imagem de navegador.
- **Entrega 4-S (parte B):** acesso silencioso ver + controlar, com a política de contrato; a transparência é o contrato, as reuniões e a ciência registrada, não um sinal na tela.
- **Imagem de jogo na ocorrência:** junto da parte A, só se você aprovar a mudança no módulo 5.

## Não fazer

- Supervisão, imagem ou acesso silencioso em terminal de **cliente**. Nunca.
- Qualquer coleta **sem** a ciência registrada do funcionário (contrato + reuniões + "Entendi" com data no servidor).
- Registrar **tudo** que a pessoa abre: só o que bate na lista; o resto morre no computador.
- Teclas digitadas, microfone, câmera, gravação contínua de tela, leitura de conteúdo de conversa. Continuam proibidos.
- Gravar nome ou site na cadeia de auditoria (ela não se apaga): lá vai só o número da ocorrência e o código de verificação.

## Riscos

- **Sem sinal na tela, a prova de que avisou vive fora do computador.** Tirar o indicador da bandeja deixa a empresa sem a defesa mais fácil numa discussão judicial; o que resta é o contrato, a reunião e a ciência registrada, que por isso precisam estar guardados e fáceis de mostrar. É a escolha de maior risco do desenho, e foi do dono.
- **Mais poder, mais responsabilidade:** acesso silencioso + controle num computador significa que uma versão falsa do agente daria à empresa errada o controle das máquinas. Quem segura isso é a assinatura das versões com a chave fora do servidor (decisão 25) e o certificado (entrega 3).
- **Jurídico incerto:** sem decisão conhecida sobre esse desenho exato. A notificação é sólida; a demissão depende do advogado.
- **Burla, e o limite honesto do RMM:** jogo no navegador ou máquina com login compartilhado ainda entram no registro; **celular e qualquer coisa fora do computador, não** — o RMM vê a tela da máquina, e o resto é caso de **CFTV (câmera)**, não deste programa. O painel deve dizer que a ausência de ocorrência não prova bom uso, e a notificação diz "usuário do Windows", nunca "foi Fulano".
