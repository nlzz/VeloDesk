# Índice de auditoria — planos e desenhos do VeloDesk

> Montado em 2027-01-02 para auditoria pessoal do dono. Lista todo plano (`plans/`, com caixas de marcar) e desenho (`specs/`, a decisão e o porquê), mais os documentos de autoridade. Caminhos a partir da raiz do repositório `D:\Code\VeloDesk`.
>
> **Commit:** vários arquivos abaixo ainda estão só na árvore de trabalho, **sem commit** (marcados `sem commit`). Nada foi enviado para a VPS nem publicado.

## 1. Autoridade (valem sobre o resto, nesta ordem)

| Documento | O que é | Estado |
| :--- | :--- | :--- |
| `docs/DECISOES.md` | As decisões que prevalecem sobre a arquitetura e os módulos. Leia primeiro. | commitado (`82e4338`) |
| `docs/ARQUITETURA_VELODESK.md` | A arquitetura geral e os três tipos de terminal/acesso. | commitado |
| `docs/modulos/01..07-*.md` | Os sete módulos originais (identidade, enrollment, autorização, sinalização, auditoria/monitoramento, interface, infra). Base; partes reescritas pelas DECISOES. | commitado |

## 2. Entregas, na ordem do roadmap

O roadmap está em `docs/superpowers/specs/2026-12-31-presenca-e-funcoes-remotas-design.md` (seção "Entregas").

| # | Entrega | Desenho (`specs/`) | Plano (`plans/`) | Estado |
| :--- | :--- | :--- | :--- | :--- |
| 1 | Lista ao vivo, sem botões falsos | presença (abaixo) | `docs/superpowers/plans/2027-01-01-lista-ao-vivo.md` | **feita e publicada** (2027-01-01) |
| 2 | Atualização automática + despedida + acesso com administrador | `docs/superpowers/specs/2026-12-31-atualizacao-automatica-design.md` | `docs/superpowers/plans/2027-01-01-atualizacao-automatica.md` e `docs/superpowers/plans/2027-01-01-instalacao-e-troca-de-versao.md` | planos e código commitados (`82e4338`, `6c47c13`) e no **PR #1** (base `dev`); **prova com administrador no PC ainda parada**; merge/deploy a cargo do dono |
| 1–7 | Presença e todas as funções remotas (o mapa das 7 entregas) | `docs/superpowers/specs/2026-12-31-presenca-e-funcoes-remotas-design.md` | — | aprovado |
| — | Configurações do gerente | `docs/superpowers/specs/2026-12-31-configuracoes-do-gerente-design.md` | `docs/superpowers/plans/2026-12-31-configuracoes-do-gerente.md` | aprovado |

## 3. Supervisão e os três tipos de acesso (na fila, depois das entregas 1–3)

| Assunto | Desenho (`specs/`) | Estado |
| :--- | :--- | :--- |
| **Tipo 2** — a empresa nos próprios terminais (registro de uso, imagem, tela ao vivo, assumir controle, silencioso por contrato, sem aviso na tela, auditoria total) | `docs/superpowers/specs/2027-01-01-supervisao-terminais-corporativos-design.md` | **aprovado 2027-01-02** · commitado (`82e4338`) · contradições de bandeja/aviso corrigidas 2027-01-02 |
| **Tipo 3** — o seu acesso de fornecedor (RMM) às empresas clientes (break-glass que dura, ligado pela empresa, silencioso sem aviso na tela, painel de visibilidade obrigatório) | `docs/superpowers/specs/2027-01-01-acesso-do-fornecedor-tipo-3-design.md` | **aprovado 2027-01-02** · commitado (`82e4338`) · contradições internas corrigidas 2027-01-02 |

Os três tipos, resumidos, estão na seção "Os três tipos de acesso" do desenho do tipo 2.

## 4. O que depende de pessoa, não de código

- **Prova da entrega 2 no seu PC:** a versão de teste `1.1.2` está **instalada** agora (serviço `VeloDeskAgent`). Faltam, com você na frente: atendimento com a pergunta do Windows e a tela bloqueada, sair/reiniciar/desligar e, no fim, **retirar**. O `1.0.0` de produção segue intacto.
- **Advogado da empresa:** a parte jurídica dos tipos 2 e 3 (base legal, contrato/DPA, acesso sem aviso na tela) precisa da validação dele antes do primeiro cliente.
- **Commit, push e deploy:** cada um pede o seu ok; o servidor vai antes do agente 1.1.0.
