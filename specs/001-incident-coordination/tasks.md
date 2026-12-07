---

description: "Tâches d’implémentation pour la coordination des incidents"
---

# Tasks: Coordination des incidents

**Input** — Documents de `specs/001-incident-coordination/`.

**Prerequisites** — [Plan](plan.md), [spécification](spec.md), [recherche](research.md),
[modèle de données](data-model.md), [contrat HTTP](contracts/http-v1.md),
[contrat des clients](contracts/clients.md), [contrat de stockage](contracts/storage.md)
et [guide de recette](quickstart.md).

**Tests** — Pour chaque comportement, écrire et lancer les tests avant son implémentation,
puis conserver la preuve de l’échec attendu. Le lot SQLite utilise des fichiers temporaires
réels, des barrières de synchronisation et une horloge contrôlée pour les courses et les
frontières de délai.

**Organization** — Les phases 1 à 11 retracent la livraison PostgreSQL (`02b2f44`).
Pour SQLite, commencer à [la phase 12](#phase-12--préparation-du-portage-sqlite).
Les cinq cases historiques ouvertes (T047, T049, T057–T059) attendent les preuves du lot
SQLite indiquées dans la section [dépendances](#dépendances-du-lot-sqlite).

## Format: `[ID] [P?] [Story?] Description`

Chaque ligne commence par une case et un identifiant. `[P]` indique qu’une tâche peut
avancer en parallèle avec les tâches nommées dans les exemples, une fois leurs prérequis
communs remplis. `[USn]` relie la tâche à son parcours.

## Path Conventions

Les chemins de travail sont relatifs à la racine du dépôt. Les liens vers le modèle
renvoient au fichier canonique et nomment les champs exacts.

## Phase 1: Setup (Shared Infrastructure)

**Purpose** — Initialiser le module, les points d’entrée et l’environnement de tests.

- [X] T001 Initialiser Go 1.26 et les points d’entrée compilables du service et du CLI dans `go.mod`, `cmd/coord-server/main.go` et `cmd/coord/main.go`. Déclarer pgx, le client OIDC et OpenTelemetry au moment de leur intégration.
- [X] T002 [P] Préparer le banc PostgreSQL 17 et l’émetteur OIDC de test, les deux personnes et espaces fictifs, les barrières de synchronisation et la commande de tests avec le tag `integration` dans `tests/integration/harness_test.go` et `tests/integration/issuer_test.go`.
- [X] T003 [P] Décrire la configuration locale, les commandes de démarrage et le lancement des tests Go et PostgreSQL dans `docs/developpement.md`, à partir de `specs/001-incident-coordination/quickstart.md`.

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose** — Mettre en place les garanties partagées avant les premières publications.

- [X] T004 [P] Écrire les tests de contrat OIDC et d’appairage en terminal, de stockage local du CLI et de vérification des droits par espace avec identités fictives dans `tests/integration/foundation_identity_test.go` et `cmd/coord/auth_test.go` (FR-011, FR-012, FR-013).
- [X] T005 [P] Écrire les tests de rejet des secrets et des erreurs du détecteur sur titres, noms libres, annonces et résultats, et vérifier l’absence de valeurs dans les diagnostics dans `internal/publish/content_test.go` et `tests/integration/foundation_content_test.go` (FR-014, FR-015).
- [X] T006 [P] Écrire les tests HTTP et CLI de schéma, limites, enveloppe d’erreur et sortie JSON unique, puis les tests de télémétrie sans corps ni identifiant sensible dans `internal/httpapi/protocol_test.go`, `cmd/coord/protocol_test.go` et `tests/integration/foundation_telemetry_test.go` (FR-010, FR-019).
- [X] T007 [P] Écrire les tests d’interruption après écriture confirmée, de redémarrage contre le même PostgreSQL et de restauration isolée depuis une sauvegarde dans `tests/integration/continuity_test.go` (FR-017–019, SC-005). Exécuter les cas avant les migrations et le raccordement PostgreSQL.
- [X] T008 Mettre en place la configuration `serve --config`, le pool pgx, le moteur de migrations et la fermeture du service dans `cmd/coord-server/config.go`, `cmd/coord-server/migrate.go` et `cmd/coord-server/main.go`. Vérifier les réglages de durabilité et utiliser le stockage primaire.
- [X] T009 Créer les tables d’identité, espaces, délégations et audit dans `cmd/coord-server/migrations/001_access.sql`. Appliquer [Personne.person_id](data-model.md), [Personne.issuer](data-model.md), [Personne.subject](data-model.md), [Personne.display_name](data-model.md), [Instance d’agent.agent_id](data-model.md), [Instance d’agent.person_id](data-model.md), [Instance d’agent.display_name](data-model.md), [Délégation.grant_id](data-model.md), [Délégation.person_id](data-model.md), [Délégation.agent_id](data-model.md), [Délégation.space_id](data-model.md), [Délégation.permissions](data-model.md), [Délégation.expires_at](data-model.md), [Délégation.revoked_at](data-model.md), [Espace et accès.space_id](data-model.md), [Espace et accès.name](data-model.md), [Espace et accès.person_id](data-model.md), [Espace et accès.can_read](data-model.md), [Espace et accès.can_write](data-model.md), [Espace et accès.can_manage_access](data-model.md) et [Audit d’accès.audit_id](data-model.md), [Audit d’accès.occurred_at](data-model.md), [Audit d’accès.person_id](data-model.md), [Audit d’accès.agent_id](data-model.md), [Audit d’accès.space_id](data-model.md), [Audit d’accès.operation](data-model.md), [Audit d’accès.outcome](data-model.md).
- [X] T010 Mettre en place l’évaluation transactionnelle des droits, les verrous d’espace, l’audit attribué et le provisionnement initial de l’espace documenté dans `internal/coord/access.go`, `internal/coord/audit.go` et `docs/administration.md`. Tester que les actes rejoués et les lectures appliquent les droits courants.
- [X] T011 Mettre en place HTTPS derrière l’ingress approuvé, routage v1, validation commune et erreurs publiques dans `internal/httpapi/protocol.go`. Fournir le transport CLI et ses sorties normalisées dans `cmd/coord/client.go` et `cmd/coord/output.go`. Configurer OpenTelemetry hors du chemin critique, avec attributs bornés pour le service, le CLI, le web et les accès SQL dans `internal/coord/telemetry.go`.
- [X] T012 Implémenter OIDC Code avec PKCE, la session navigateur sécurisée, le contrôle CSRF et l’appairage interactif à portée et durée limitées dans `internal/identity/oidc.go`, `internal/identity/device.go` et `internal/httpapi/auth.go`. Implémenter `coord auth start` et `auth finish` avec le répertoire privé en mémoire dans `cmd/coord/auth.go`.
- [X] T013 Mettre en place la validation et la détection locale avant empreinte, stockage et diffusion dans `internal/publish/content.go`. Documenter les formats pris en charge et le refus générique dans `docs/detection-des-secrets.md`.
- [X] T014 Vérifier le passage des tests du socle et documenter la configuration de connexion et les signaux opérationnels dans `docs/identite.md` et `docs/observabilite.md`. Utiliser des exemples sans données d’incident.

**Checkpoint** — Deux personnes fictives peuvent utiliser leur identité et autoriser leur
agent. Les tests de droits, de traitement de contenu et de télémétrie passent.

## Phase 3: User Story 1 - Suivre une enquête partagée (Priority: P1) — MVP

**Goal** — Ouvrir un fil et rendre les hypothèses, actions et résultats visibles dans un ordre commun.

**Independent Test** — Deux ingénieurs lisent le même fil publié par deux agents. Une
publication rejouée reste unique et une action sans résultat reste identifiable.

### Tests for User Story 1

- [X] T015 [P] [US1] Écrire les tests de contrat v1 des espaces, des fils et des entrées ainsi que des commandes `spaces`, `threads` et `entries` dans `tests/integration/us1_contract_test.go` et `cmd/coord/us1_test.go` (FR-001–003, FR-010).
- [X] T016 [P] [US1] Écrire la recette à deux agents, le test d’ordre avec deux transactions concurrentes et les cas de réponse perdue, de clé réutilisée avec un autre contenu et de nouvelle publication du même texte dans `tests/integration/us1_timeline_test.go` (SC-001).

### Implementation for User Story 1

- [X] T017 [US1] Créer le fil, ses entrées, les liens d’action et le registre de mutations dans `cmd/coord-server/migrations/002_threads.sql`. Appliquer [Fil.thread_id](data-model.md), [Fil.space_id](data-model.md), [Fil.title](data-model.md), [Fil.created_at](data-model.md), [Fil.last_seq](data-model.md), [Entrée.entry_id](data-model.md), [Entrée.thread_id](data-model.md), [Entrée.seq](data-model.md), [Entrée.accepted_at](data-model.md), [Entrée.kind](data-model.md), [Entrée.person_id](data-model.md), [Entrée.agent_id](data-model.md), [Entrée.payload](data-model.md), [Action annoncée.thread_id](data-model.md) et [Mutation confirmée.operation](data-model.md), [Mutation confirmée.scope_id](data-model.md), [Mutation confirmée.person_id](data-model.md), [Mutation confirmée.agent_id](data-model.md), [Mutation confirmée.key](data-model.md), [Mutation confirmée.request_digest](data-model.md), [Mutation confirmée.result_ref](data-model.md). Relier [Action annoncée.identité de l’entrée de départ](data-model.md) à l’entrée initiale. La contrainte de rattachement à la tâche est ajoutée en US2.
- [X] T018 [US1] Implémenter la création, la publication, la lecture ordonnée, le rejeu sous droits courants et la projection des résultats dans `internal/coord/thread.go` et `internal/coord/mutation.go`. Confirmer la réponse après le commit et produire la notification dans la transaction.
- [X] T019 [US1] Exposer les routes de découverte, de création et de publication, la lecture paginée immédiate et la vue humaine initiale en lecture dans `internal/httpapi/threads.go` et `internal/httpapi/views/thread_read.html`. Relier la publication et la lecture au CLI dans `cmd/coord/threads.go` et `cmd/coord/entries.go`.
- [X] T020 [US1] Vérifier le parcours à deux lecteurs et deux agents et documenter les commandes, les erreurs, les résultats inconnus et le rejeu dans `docs/fils.md`. Conserver les preuves du test SC-001 dans la PR.

**Checkpoint** — Le fil partagé est démontrable. Le suivi différé et la reprise arrivent en US3.

## Phase 4: User Story 2 - Se répartir les pistes sans conflit (Priority: P1)

**Goal** — Créer une tâche depuis une piste et protéger toute opération après expiration.

**Independent Test** — Deux agents demandent la même tâche. Un seul la prend, puis une
nouvelle prise invalide les opérations liées à la génération antérieure.

### Tests for User Story 2

- [X] T021 [P] [US2] Écrire les tests de contrat pour liste, création, prise, renouvellement et clôture d’une tâche, les codes de conflit et les commandes CLI correspondantes dans `tests/integration/us2_contract_test.go` et `cmd/coord/us2_test.go` (FR-004–006).
- [X] T022 [P] [US2] Écrire les tests de 100 courses à deux agents, des frontières de l’échéance, du retour du même agent avec une nouvelle génération et du caractère terminal de la clôture dans `tests/integration/us2_reservation_test.go` (SC-002).

### Implementation for User Story 2

- [X] T023 [US2] Créer les tâches et la contrainte de rattachement des actions à leur tâche du même fil dans `cmd/coord-server/migrations/003_tasks.sql`. Appliquer [Tâche.task_id](data-model.md), [Tâche.thread_id](data-model.md), [Tâche.source_entry_id](data-model.md), [Tâche.generation](data-model.md), [Tâche.holder_agent_id](data-model.md), [Tâche.expires_at](data-model.md), [Tâche.closed_at](data-model.md) et [Action annoncée.référence facultative à une tâche](data-model.md).
- [X] T024 [US2] Implémenter la prise, le renouvellement et la clôture transactionnels et la lecture de l’état effectif dans `internal/coord/task.go`. Préserver l’ordre des verrous, l’horodatage après verrou et l’historique attribué du fil selon le modèle.
- [X] T025 [US2] Exposer les routes v1 des tâches dans `internal/httpapi/tasks.go` et les commandes `tasks` dans `cmd/coord/tasks.go`. Documenter génération, échéance et portée de la réservation dans `docs/taches.md`.
- [X] T026 [US2] Exécuter le scénario SC-002, dont une expiration réelle de cinq minutes, et conserver ses résultats dans `specs/001-incident-coordination/quickstart.md` ou la PR.

**Checkpoint** — L’expiration rend la piste disponible et les demandes périmées échouent.

## Phase 5: User Story 3 - Se parler et s’attendre (Priority: P1)

**Goal** — Attendre une réponse sans boucle et reprendre la lecture sans trou.

**Independent Test** — Un agent mentionne un humain ou un agent, reçoit sa réponse ou
une échéance, puis rattrape 100 entrées après un arrêt et une reconnexion.

### Tests for User Story 3

- [X] T027 [P] [US3] Écrire les tests des contrats de mentions, d’attente, de lecture différée, de reprise et de confirmation via l’API et le CLI dans `tests/integration/us3_contract_test.go` et `cmd/coord/us3_test.go` (FR-007–009).
- [X] T028 [P] [US3] Écrire les tests de réponse déjà présente, publiée à la frontière ou tardive, d’un destinataire non autorisé et de déconnexion du listener dans `tests/integration/us3_wait_test.go` (SC-003).
- [X] T029 [P] [US3] Écrire les tests du rattrapage à 100 entrées, des publications pendant la transition vers l’attente et de la confirmation perdue ou hors préfixe dans `tests/integration/us3_resume_test.go` (SC-003).

### Implementation for User Story 3

- [X] T030 [US3] Créer les mentions et positions persistantes dans `cmd/coord-server/migrations/004_resume.sql`. Appliquer [Mention.entry_id](data-model.md), [Mention.recipient_kind](data-model.md), [Mention.recipient_id](data-model.md) et [Position de lecture.person_id](data-model.md), [Position de lecture.agent_id](data-model.md), [Position de lecture.thread_id](data-model.md), [Position de lecture.issued_through](data-model.md), [Position de lecture.ack_through](data-model.md). Utiliser les liens de réponse du modèle et du contrat.
- [X] T031 [US3] Implémenter `LISTEN/NOTIFY`, l’inscription avant la lecture, les limites d’attente, la terminaison sur déconnexion et le réveil sur changement de droit dans `internal/coord/listener.go`. Appuyer chaque réponse sur une lecture fraîche des droits et de l’historique.
- [X] T032 [US3] Implémenter la validation des mentions, leur lecture par le destinataire et la décision finale à l’échéance dans `internal/coord/mentions.go`. Implémenter le rattrapage contigu, la livraison différée et la confirmation monotone dans `internal/coord/resume.go`.
- [X] T033 [US3] Relier les routes de mentions, d’attente et de position dans `internal/httpapi/waits.go` et `internal/httpapi/resume.go`. Activer `wait_seconds` sur l’API de l’historique dans `internal/httpapi/threads.go` et exposer les commandes dans `cmd/coord/waits.go` et `cmd/coord/resume.go`.
- [X] T034 [US3] Vérifier les scénarios SC-003 et documenter échéances, réveils, erreurs transitoires et traitement des entrées redélivrées dans `docs/reprise.md`.

**Checkpoint** — Une reconnexion conserve l’ordre et la dernière position confirmée.

## Phase 6: User Story 4 - Voir et participer en tant qu’humain (Priority: P2)

**Goal** — Lire et répondre depuis le navigateur, avec les mêmes attributions et états que le CLI.

**Independent Test** — Un lecteur compare la vue web aux données servies à l’agent. Un
ingénieur autorisé répond et les deux clients retrouvent le lien avec le message d’origine.

### Tests for User Story 4

- [X] T035 [P] [US4] Écrire les tests de contrat des pages d’espace et de fil pour les attributions, actions, réservations, positions et refus d’écriture dans `tests/integration/us4_web_test.go` (FR-010, FR-013).
- [X] T036 [P] [US4] Écrire le test de parité navigateur et API sur une réponse, et le test de rendu inerte sans chargement distant pour le texte accepté dans `tests/integration/us4_parity_test.go` (FR-010, FR-015).

### Implementation for User Story 4

- [X] T037 [US4] Compléter les vues des espaces et du fil, les formulaires de publication, de réponse et de création de tâche, ainsi que l’affichage des mentions, échéances et positions dans `internal/httpapi/web_threads.go`, `internal/httpapi/views/spaces.html` et `internal/httpapi/views/thread_read.html`.
- [X] T038 [US4] Brancher le suivi de l’historique et l’actualisation de l’état à l’échéance dans `internal/httpapi/static/thread.js`. Vérifier la parité et documenter le parcours humain dans `docs/interface.md`.

**Checkpoint** — Un ingénieur suit et alimente l’enquête depuis l’interface humaine.

## Phase 7: User Story 5 - Accéder avec son identité d’entreprise (Priority: P2)

**Goal** — Administrer les droits d’espace et révoquer les délégations pendant une attente.

**Independent Test** — Deux identités testent les droits dans deux espaces, puis un
administrateur retire l’accès alors qu’une réponse est attendue.

### Tests for User Story 5

- [X] T039 [P] [US5] Écrire les tests de contrat du réglage des droits et de la révocation depuis le navigateur, avec authentification, portée et contrôle CSRF dans `tests/integration/us5_contract_test.go` (FR-011–013).
- [X] T040 [P] [US5] Écrire les tests de lecture seule, de refus inter-espace et de révocation ou d’expiration pendant une attente ou une reprise dans `tests/integration/us5_revocation_test.go` (SC-004).

### Implementation for User Story 5

- [X] T041 [US5] Implémenter le réglage transactionnel des droits et la révocation des délégations avec signal et audit dans `internal/coord/members.go` et `internal/identity/revoke.go`. Brancher le traitement des révocations et de l’expiration dans `internal/coord/listener.go`.
- [X] T042 [US5] Exposer l’administration d’espace v1 et les vues humaines de droits et de délégations dans `internal/httpapi/members.go`, `internal/httpapi/views/members.html` et `internal/httpapi/views/delegations.html`. Mettre à jour `docs/administration.md` et `docs/identite.md` avec les procédures d’accès et de révocation.

**Checkpoint** — Les droits par espace s’appliquent aux sessions en cours, aux rejeux et aux attentes.

## Phase 8: User Story 6 - Garder une trace pour le postmortem (Priority: P3)

**Goal** — Copier la chronologie attribuée en vue de la publier manuellement.

**Independent Test** — Comparer la copie à un fil d’essai jusqu’à sa borne de lecture,
puis la coller dans le canal de test autorisé.

### Tests for User Story 6

- [X] T043 [P] [US6] Écrire les tests de contrat v1, CLI et interface de copie avec refus hors droits et stabilité de la borne pendant des écritures concurrentes dans `tests/integration/us6_contract_test.go` et `cmd/coord/us6_test.go` (FR-016, FR-017).
- [X] T044 [P] [US6] Écrire le test de comparaison de la copie avec l’ordre du fil, ses auteurs, ses horodatages et ses liens dans `tests/integration/us6_timeline_test.go` (SC-006).

### Implementation for User Story 6

- [X] T045 [US6] Implémenter la lecture autorisée de l’historique et son rendu jusqu’à la borne confirmée dans `internal/coord/timeline.go`. Exposer la route v1 et `timeline copy` dans `internal/httpapi/timeline.go` et `cmd/coord/timeline.go`.
- [X] T046 [US6] Ajouter l’action de copie dans `internal/httpapi/views/thread_read.html` et `internal/httpapi/static/thread.js`. Vérifier la recette SC-006 et documenter la copie manuelle dans `docs/postmortem.md`.

**Checkpoint** — La chronologie du fil peut être copiée depuis les deux interfaces.

## Phase 9: Polish & Cross-Cutting Concerns

**Purpose** — Valider la continuité, les clients cibles et les preuves de livraison.

- [ ] T047 [P] Décrire la topologie isolée, la configuration TLS/OIDC, la sauvegarde chiffrée, les limites d’attente, les opérations de restauration et les choix de rétention avec l’exploitation dans `docs/exploitation.md`.
- [X] T048 [P] Préparer la vérification avec données fictives de Claude Code, Codex et Gilfoyle, de la frontière de traitement et des commandes approuvées dans `docs/compatibilite-agents.md`.
- [ ] T049 Exécuter les suites Go, le détecteur de courses et les scénarios de `specs/001-incident-coordination/quickstart.md`. Consigner les résultats SC-001 à SC-006, la coupure de production simulée de 30 minutes avec nouvelle connexion, l’essai séparé de restauration, les trois clients et la télémétrie filtrée dans `docs/recette-incidents.md`.

## Dependencies & Execution Order

### Phase Dependencies

- `T001 → {T002, T003} → {T004, T005, T006, T007} → T008–T014`.
- Le socle précède toute implémentation de la phase 3. La préparation des tests peut
  utiliser des fixtures de contrat avant que le comportement ne soit disponible.
- La phase 9 suit les parcours. Automatiser les scénarios de continuité dès T007. T047 et T048 peuvent avancer indépendamment avant T049.

### User Story Dependencies

```text
Socle → US1 ┬→ US2 ─┐
            └→ US3 ─┴→ US4 → US5 → US6 → Recette finale
```

- US2 et US3 partagent le fil et son journal, mais leurs migrations et services sont
  distincts. Appliquer la migration des tâches avant celle des positions lors de
  l’intégration des deux lots.
- US4 utilise les vues publiques des tâches et positions. US5 exerce la révocation sur
  l’attente de US3 et l’interface de US4. US6 utilise le fil, les droits et la vue de
  US4 avec les états de tâche et liens déjà livrés.
- Chaque test indépendant peut créer ses fixtures sans rejouer les parcours précédents.

### Within Each User Story

1. L’auteur écrit et exécute les tests de contrat et de parcours.
2. L’auteur applique les contraintes du modèle et branche les cas d’usage.
3. L’auteur expose les comportements, leurs erreurs et leurs signaux.
4. Le réviseur vérifie la recette et la documentation dans la PR du comportement.

### Parallel Opportunities

Les tests marqués `[P]` dans un même groupe travaillent dans des fichiers distincts.
Dans US2 et US3, les migrations peuvent être préparées séparément. Échelonner les
modifications des points d’entrée partagés et conserver l’ordre SQL du dépôt.

## Parallel Example: User Story 1

| Parcours | Tâches à lancer ensemble après les prérequis de la phase |
| --- | --- |
| US1 | T015 contrat API et CLI, T016 historique et rejeu. |
| US2 | T021 contrat, T022 courses et expiration. |
| US3 | T027 contrat, T028 réponses et listener, T029 rattrapage. |
| US4 | T035 contrat web, T036 parité et rendu. |
| US5 | T039 contrat des droits, T040 révocation. |
| US6 | T043 contrat de copie, T044 contenu et ordre de la chronologie. |

## Implementation Strategy

### MVP First (User Story 1 Only)

Livrer le socle et US1 pour démontrer une enquête partagée à deux humains et deux
agents avec attribution et filtre de publication. Vérifier ce jalon séparément.

### Incremental Delivery

Livrer US2 et US3 pour compléter les parcours P1. Ajouter la parité web, la gestion
complète des droits et la copie. Confirmer la recette de continuité et la frontière de
traitement avant d’utiliser des données d’incident réelles.

### Parallel Team Strategy

Répartir d’abord les contrats et tests de parcours. Après US1, séparer l’implémentation
des tâches et celle des mentions et positions. Intégrer ensemble les migrations, les
signaux de réveil et les points d’entrée avant de brancher l’interface complète.

## Notes

La phase de recette mesure le comportement. Les cases du présent fichier reflètent
l’avancement de chaque lot. Les contrats et le modèle restent les références des formats
et des contraintes.

## Phase 10: Convergence

- [X] T050 CRITICAL — F01. Ajouter des tests PostgreSQL déterministes dans `tests/integration/product_it_test.go`, `tests/integration/expiry_real_test.go` et un test dédié à l’export dans `tests/integration/timeline_concurrency_test.go`. Vérifier l’ordre de validation des publications concurrentes, la course entre renouvellement, clôture et nouvelle prise autour de l’échéance, et la copie pendant une publication. Comparer les horodatages, auteurs, relations et entrées jusqu’à la borne annoncée. Sources Constitution IV, FR-003, FR-006, FR-016, T016, T022 et T043–T044 (partial)
- [X] T051 CRITICAL — F02. Ajouter un essai d’arrêt et redémarrage du processus `coord-server` contre la même base dans `tests/integration/continuity_test.go`. Vérifier la reprise après interruption de la connexion LISTEN, avec reproduction contrôlée de la perte de notification et relecture depuis la dernière position confirmée. Rendre l’état d’écoute observable dans `cmd/coord-server/main.go` et `internal/coord/listener.go`. Sources Constitution IV, FR-009, FR-018, FR-019, T007 et T028 (partial)
- [X] T052 CRITICAL — F03. Actualiser les positions confirmées et les états et droits visibles dans un fil web ouvert, même en l’absence de nouvelle publication. Empêcher toute réponse de rafraîchissement ancienne de remplacer un état plus récent ou son échéance dans `internal/httpapi/static/thread.js`. Adapter le signal de changement dans `internal/coord/resume.go` si nécessaire et couvrir un fil silencieux ainsi que deux réponses inversées dans un test navigateur. Sources Constitution II, FR-004, FR-009, FR-010 et T037–T038 (partial)
- [X] T053 CRITICAL — F04. Exposer la consultation et la révocation des délégations avec un contrat JSON v1 dans `internal/httpapi/auth.go` et `specs/001-incident-coordination/contracts/http-v1.md`. Réutiliser la vérification d’identité humaine, la portée par propriétaire et l’audit. Tester les résultats et erreurs stables, le refus d’un appel hors droits et le maintien de la protection CSRF des mutations navigateur. Sources Constitution II, FR-010, FR-012 et T042 (missing)
- [X] T054 CRITICAL — F05. Instrumenter l’issue et la durée perçues des parcours du navigateur, y compris les échecs locaux, dans `internal/httpapi/static/thread.js` et le récepteur applicatif associé. Transmettre uniquement des familles d’opérations et d’erreurs à cardinalité bornée vers le collecteur Formance configuré. Tester le filtrage des attributs et documenter les signaux dans `docs/observabilite.md`. Sources Constitution V, FR-019, plan.md et T011 (partial)
- [X] T055 HIGH — F06. Signaler explicitement l’échéance expirée au titulaire qui tente de renouveler ou de clôturer sa réservation dans `internal/coord/task.go` et `internal/httpapi/product.go`. Documenter le résultat machine, conserver HTTP 409 et distinguer en test l’expiration de la clôture terminale et de la génération remplacée. Sources FR-006, US2/AC3 et T021–T025 (partial)
- [X] T056 HIGH — F07. Supprimer la copie du texte de publication dans les attributs DOM de `internal/httpapi/static/thread.js`. Sur refus `secret_detected`, effacer les copies contrôlées par l’application et conserver le rejeu idempotent après une panne réseau pour une publication valide. Tester avec une valeur fictive l’absence de rétention côté navigateur, la réponse filtrée et l’absence de la valeur dans la copie et la sauvegarde restaurée. Sources FR-003, FR-014, SC-004 et T005 (partial)
- [ ] T057 HIGH — F08. Avec l’exploitation Formance, confirmer dans `docs/exploitation.md` la topologie isolée et les dépendances DNS, TLS, OIDC et télémétrie, puis consigner la rétention, les objectifs de reprise et les preuves de sauvegarde chiffrée et de restauration. Sources FR-017, FR-018, plan.md et T047 (partial)
- [ ] T058 HIGH — F09. Exécuter dans le domaine cible la recette de panne simulée de 30 minutes décrite dans `specs/001-incident-coordination/quickstart.md` avec deux ingénieurs et deux agents. Vérifier la nouvelle connexion OIDC, les sessions déjà ouvertes, la publication, la réservation et la lecture des entrées confirmées après redémarrage. Consigner les résultats et les conditions de l’exercice dans `docs/recette-incidents.md`. Sources FR-018, SC-005 et T049 (partial)
- [ ] T059 HIGH — F10. Compléter `docs/compatibilite-agents.md` avec une procédure exécutable pour Claude Code, Codex et Gilfoyle. Vérifier dans chacun des environnements approuvés l’appairage, la lecture, une publication fictive et la reprise, puis consigner les résultats et la frontière de traitement dans `docs/recette-incidents.md`. Sources FR-011, FR-017 et T048–T049 (partial)

## Phase 11: Convergence

- [X] T060 HIGH — F11. Ajouter un test de contrat CLI dans `cmd/coord/us2_test.go` qui vérifie que le renouvellement et la clôture conservent le code `reservation_expired` renvoyé en HTTP 409. Aligner la liste des réponses reconnues dans `cmd/coord/client.go` sur l’API sans confondre l’expiration, `reservation_lost` et une indisponibilité temporaire. Sources FR-006, FR-010, US2/AC3 et T055 (partial)
- [X] T061 HIGH — F12. Désactiver ou effacer immédiatement les formulaires et le fil de navigation à la désélection ou au changement d’espace dans `internal/httpapi/static/thread.js`. Lier chaque mutation à l’espace affiché et écarter les réponses d’une sélection périmée. Ajouter des régressions Chromium pour une sélection vide et un changement retardé entre deux espaces autorisés, couvrant la création de fil et la mise à jour des droits. Sources FR-001, FR-010, US1/AC1 et T052 (partial)
- [X] T062 HIGH — F13. Faire terminer une attente démarrée avant une révocation du droit de lecture, même si les droits sont rétablis avant son réveil. Conserver un marqueur de révocation durable limité à l’espace et à la personne dans la couche d’accès de `internal/coord/store.go`, puis le vérifier au réveil dans `internal/coord/listener.go`. Tester sous PostgreSQL le cycle contrôlé révocation–rétablissement et vérifier qu’une nouvelle attente autorisée peut démarrer. Sources FR-008, FR-012, US5/AC3 et T040 (partial)

## Phase 12 — Préparation du portage SQLite

- [X] T063 Préparer des fixtures Go réutilisables avec une base SQLite par `t.TempDir()`, un émetteur OIDC local, deux personnes et deux espaces. Prévoir des barrières explicites autour de la transaction et du réveil, une horloge contrôlée et une connexion indépendante pour tenir le verrou SQLite dans `tests/integration/sqlite_fixture_test.go`. Épingler dans `go.mod` et `go.sum` une version de `modernc.org/sqlite` compatible Go 1.26 qui embarque le correctif WAL de R1.

## Phase 13 — Socle SQLite

- [X] T064 [P] Écrire les tests de configuration et du binaire pour `init-db`, la base absente, l’exclusion entre deux processus, WAL, `synchronous=FULL`, les clés étrangères sur les connexions rouvertes, une migration échouée suivie d’une relance et la conservation des données après réouverture dans `cmd/coord-server/config_test.go` et `cmd/coord-server/migration_integration_test.go`. Exécuter les cas et consigner l’échec attendu avant T075–T077.
- [X] T065 [P] Écrire les tests de transactions SQLite dans `tests/integration/sqlite_transaction_test.go`. Vérifier l’attente bornée de la connexion et du verrou, l’annulation sans effet partiel, l’audit atomique, l’échantillon d’heure après acquisition de l’écrivain et le rejeu sous droits courants. Exécuter les cas et consigner l’échec attendu avant T075–T077.
- [X] T066 [P] Adapter les tests de connexion OIDC, de CSRF, d’approbation et d’échange à usage unique, de portée, d’expiration et d’absence de jeton en clair dans `tests/integration/foundation_identity_test.go` et `internal/identity/auth_test.go`. Consigner les échecs du parcours SQLite avant T077.

### Tests des parcours et de l’exploitation

Préparer les tests US1, US2, US3, US5 et US6 avant le changement commun de stockage.
Le parcours US4 reprend le test Chromium existant sur le pilote SQLite après ce changement.

- [X] T067 [P] Adapter les tests HTTP et CLI de création, publication et pagination dans `tests/integration/product_it_test.go` et `cmd/coord/us1_test.go`. Avec la fixture SQLite, vérifier l’ordre de deux publications concurrentes, l’absence d’entrée après rollback, le rejeu après réponse perdue, le conflit sur contenu différent et le refus de secrets dans `tests/integration/foundation_content_test.go` (SC-001, FR-014). Consigner les échecs attendus avant T078.
- [X] T068 [P] Remplacer les barrières PostgreSQL des courses de réservation dans `tests/integration/timeline_concurrency_test.go`. Tester 100 courses à deux agents, les opérations bloquées jusqu’à l’échéance, le retour du même agent avec nouvelle génération et le refus de clôture périmée. Conserver l’essai de cinq minutes dans `tests/integration/expiry_real_test.go` et vérifier les codes 409 avec `cmd/coord/us2_test.go` (SC-002). Consigner les échecs attendus avant T079.
- [X] T069 [P] Écrire les tests SQLite pour l’abonnement avant la lecture, le réveil après commit, l’absence de réveil sur rollback, la perte du mécanisme de réveil, la libération de la connexion durant l’attente, l’échéance submicroseconde et le commit d’une réponse admissible qui chevauche l’échéance dans `tests/integration/wait_deadline_test.go` et `tests/integration/sqlite_wait_test.go`. Couvrir les 100 entrées, la confirmation perdue et le refus d’une confirmation hors du préfixe servi, avec la sortie de `cmd/coord/us3_test.go` (SC-003). Consigner les échecs attendus avant T080.
- [X] T070 [P] Porter sur SQLite les tests de révocation et de délégations JSON dans `tests/integration/wait_revocation_test.go` et `tests/integration/delegations_api_test.go`. À l’aide de barrières, retirer puis rétablir la lecture avant la vérification suivante, révoquer ou laisser expirer la délégation pendant une attente et vérifier les refus en lecture seule et hors espace (SC-004). Consigner les échecs attendus avant T082.
- [X] T071 [P] Porter les barrières de l’export audité dans `tests/integration/timeline_concurrency_test.go` et vérifier les formes publiques avec `cmd/coord/us6_test.go`. Tester l’écrivain suspendu suivi d’un commit, d’un rollback ou d’un dépassement du délai, ainsi que l’export par un lecteur révoqué (SC-006). Consigner les échecs attendus avant T083.
- [X] T072 [P] Porter l’essai de redémarrage et remplacer la rupture du listener PostgreSQL par un arrêt contrôlé entre commit et réveil dans `tests/integration/continuity_process_test.go` et `internal/coord/durability_test.go`. Prouver la persistance des écritures déjà confirmées sur le même fichier, le rejeu unique de l’opération interrompue et la reprise avec la position confirmée.
- [X] T073 [P] Écrire l’essai de sauvegarde pendant des publications et de restauration isolée dans `tests/integration/continuity_test.go`. Vérifier l’intégrité, les clés étrangères, les positions, les générations et les audits à la borne sauvegardée, l’absence de secrets fictifs et la conservation du dernier instantané valide après un échec. Consigner les échecs avant T084.
- [X] T074 [P] Écrire les tests de disponibilité `sqlite` et `wakeups`, d’échec de stockage et de télémétrie sans chemin, identifiant ni charge utile dans `cmd/coord-server/health_test.go` et `internal/coord/telemetry_test.go`. Consigner les échecs avant T085.

### Mise en place du stockage

- [X] T075 Créer la filiation des migrations SQLite dans `cmd/coord-server/migrations/001_initial_sqlite.sql` et appliquer les migrations en transaction avec leur registre dans `cmd/coord-server/migrate.go`. Utiliser les types STRICT, les booléens contraints, le JSON valide et les références croisées entre entrées et tâches dès le DDL. Appliquer les définitions de [Personne.person_id](data-model.md), [Personne.issuer](data-model.md), [Personne.subject](data-model.md), [Personne.display_name](data-model.md), [Instance d’agent.agent_id](data-model.md), [Instance d’agent.person_id](data-model.md), [Instance d’agent.display_name](data-model.md), [Délégation.grant_id](data-model.md), [Délégation.person_id](data-model.md), [Délégation.agent_id](data-model.md), [Délégation.space_id](data-model.md), [Délégation.permissions](data-model.md), [Délégation.expires_at](data-model.md), [Délégation.revoked_at](data-model.md), [Espace et accès.space_id](data-model.md), [Espace et accès.name](data-model.md), [Espace et accès.person_id](data-model.md), [Espace et accès.can_read](data-model.md), [Espace et accès.can_write](data-model.md), [Espace et accès.can_manage_access](data-model.md), [Espace et accès.read_revocation_revision](data-model.md), [Audit d’accès.audit_id](data-model.md), [Audit d’accès.occurred_at](data-model.md), [Audit d’accès.person_id](data-model.md), [Audit d’accès.agent_id](data-model.md), [Audit d’accès.space_id](data-model.md), [Audit d’accès.operation](data-model.md) et [Audit d’accès.outcome](data-model.md). Le DDL inclut aussi les contraintes des entités métier référencées dans T078, T079 et T080.
- [X] T076 Ouvrir SQLite avec `database/sql`, vérifier WAL et les réglages par connexion, borner la contention et isoler la connexion d’écriture dans `cmd/coord-server/storage.go`. Valider `database_path` et `backup_directory` dans `cmd/coord-server/config.go`. Prendre le verrou exclusif du répertoire avant toute ouverture en écriture et implémenter `init-db` explicite et `serve` sur base existante dans `cmd/coord-server/main.go` conformément à `specs/001-incident-coordination/contracts/storage.md`.
- [X] T077 Raccorder le socle SQLite au démarrage dans `cmd/coord-server/main.go`. Porter la transaction commune et les lectures auditées sur `BEGIN IMMEDIATE`, vérifier les droits et lire l’heure UTC après acquisition de l’écrivain dans `internal/coord/store.go`. Porter sessions, empreintes et appairage dans `internal/identity/oidc.go` et `internal/identity/device.go` sans modifier le protocole. Coordonner le changement de signatures des chemins SQL avec T078, T079, T080 et T082 dans la même intégration pour que le binaire et les bancs compilent ensemble.

## Phase 14 — US1, suivre une enquête partagée (P1)

**Essai indépendant** — Avec deux agents et un fil neuf, les lecteurs voient le même préfixe
attribué. Un rejeu après réponse perdue rend l’entrée d’origine. Un secret fictif reste absent.

- [X] T078 [US1] Porter le fil, les références internes, la pagination et l’idempotence dans `internal/coord/thread.go` et `internal/coord/mutation.go`. Allouer la position et confirmer ensemble mutation, entrée et audit. Appliquer au DDL de `cmd/coord-server/migrations/001_initial_sqlite.sql` et aux opérations les définitions de [Fil.thread_id](data-model.md), [Fil.space_id](data-model.md), [Fil.title](data-model.md), [Fil.created_at](data-model.md), [Fil.last_seq](data-model.md), [Entrée.entry_id](data-model.md), [Entrée.thread_id](data-model.md), [Entrée.seq](data-model.md), [Entrée.accepted_at](data-model.md), [Entrée.kind](data-model.md), [Entrée.person_id](data-model.md), [Entrée.agent_id](data-model.md), [Entrée.payload](data-model.md), [Action annoncée.identité de l’entrée de départ](data-model.md), [Action annoncée.thread_id](data-model.md), [Mutation confirmée.operation](data-model.md), [Mutation confirmée.scope_id](data-model.md), [Mutation confirmée.person_id](data-model.md), [Mutation confirmée.agent_id](data-model.md), [Mutation confirmée.key](data-model.md), [Mutation confirmée.request_digest](data-model.md) et [Mutation confirmée.result_ref](data-model.md). Vérifier avec T067.

## Phase 15 — US2, se répartir les pistes sans conflit (P1)

**Essai indépendant** — Deux agents disputent 100 réservations. Chaque course a un seul
titulaire. Une réservation non renouvelée expire à cinq minutes et l’ancienne génération échoue.

- [X] T079 [US2] Porter la lecture effective, la prise, le renouvellement et la clôture dans `internal/coord/task.go`, avec comparaison d’échéance après acquisition de l’écrivain, entrée attribuée et audit dans la même transaction. Appliquer dans `cmd/coord-server/migrations/001_initial_sqlite.sql` et dans les opérations les définitions de [Tâche.task_id](data-model.md), [Tâche.thread_id](data-model.md), [Tâche.source_entry_id](data-model.md), [Tâche.generation](data-model.md), [Tâche.holder_agent_id](data-model.md), [Tâche.expires_at](data-model.md), [Tâche.closed_at](data-model.md) et [Action annoncée.référence facultative à une tâche](data-model.md). Vérifier avec T068.

## Phase 16 — US3, se parler et s’attendre (P1)

**Essai indépendant** — Après une mention, l’agent reçoit la réponse admissible ou l’échéance.
Après reconnexion, il rattrape 100 entrées ordonnées, y compris les publications concurrentes.

- [X] T080 [US3] Porter les mentions, positions et livraisons différées dans `internal/coord/resume.go`. Remplacer LISTEN/NOTIFY dans `internal/coord/listener.go` et `internal/coord/store.go` par un abonnement local par espace avant lecture et un réveil après commit, y compris pour les mutations affectant les données affichées. Respecter l’échéance stricte, la nouvelle lecture des droits et les erreurs stables du contrat HTTP. Appliquer dans `cmd/coord-server/migrations/001_initial_sqlite.sql` et dans les opérations les définitions de [Mention.entry_id](data-model.md), [Mention.recipient_kind](data-model.md), [Mention.recipient_id](data-model.md), [Position de lecture.person_id](data-model.md), [Position de lecture.agent_id](data-model.md), [Position de lecture.thread_id](data-model.md), [Position de lecture.issued_through](data-model.md) et [Position de lecture.ack_through](data-model.md). Vérifier avec T069.

## Phase 17 — US4, voir et participer en tant qu’humain (P2)

**Essai indépendant** — L’ingénieur lit et répond dans le navigateur. Les deux interfaces
montrent les mêmes auteurs, liens, droits, réservations et positions.

- [X] T081 [P] [US4] Brancher le scénario Chromium sur la fixture SQLite dans `tests/integration/browser_fixture_test.go` et `tests/browser/telemetry_test.cjs`. Vérifier la parité API et web, la réponse humaine, le rendu inerte, le rafraîchissement d’un fil silencieux et les changements de sélection et de droits (FR-010, FR-013–015). Exécuter la suite après T080. Si elle révèle un écart, conserver la régression qui échoue avant de corriger dans `internal/httpapi/static/thread.js`.

## Phase 18 — US5, accéder avec son identité d’entreprise (P2)

**Essai indépendant** — L’accès inter-espace est refusé. Retirer puis rétablir la lecture
termine l’attente initiale avec `access_revoked`, tandis qu’une nouvelle attente est autorisée.

- [X] T082 [US5] Porter la gestion de l’accès et des révocations dans `internal/coord/store.go` et `internal/identity/revoke.go`. Incrémenter [Espace et accès.read_revocation_revision](data-model.md) au retrait, préserver [Délégation.revoked_at](data-model.md) et notifier le même abonnement après commit. Comparer la révision initiale et revérifier la délégation dans la transaction de livraison dans `internal/coord/listener.go`. Vérifier avec T070.

## Phase 19 — US6, garder une trace pour le postmortem (P3)

**Essai indépendant** — La copie manuelle correspond à la borne confirmée, garde les
auteurs, dates et liens et prend moins de deux minutes dans l’exercice utilisateur.

- [X] T083 [US6] Porter la capture de borne et la lecture de la chronologie auditée dans `internal/coord/thread.go`. Préserver [Fil.last_seq](data-model.md), [Entrée.seq](data-model.md), [Entrée.accepted_at](data-model.md) et la référence d’auteur dans un même état confirmé. Propager l’indisponibilité temporaire selon le contrat dans `internal/httpapi/product.go`. Vérifier avec T071.

## Phase 20 — Exploitation et recette

- [X] T084 Livrer la sauvegarde en ligne dans `cmd/coord-server/backup.go` et brancher `SIGUSR1` dans `cmd/coord-server/main.go`. Borner une sauvegarde à la fois, vérifier et synchroniser le fichier privé avant publication. Documenter l’empreinte, la copie chiffrée hors domaine de panne et la restauration avec invalidation des sessions et délégations, contrôle des droits et retour dans `docs/exploitation.md`.
- [X] T085 Livrer la sonde `/_healthcheck` dans `cmd/coord-server/main.go` et adapter `internal/coord/telemetry.go`. Documenter les traces et métriques bornées des délais d’acquisition et de transaction, de la contention, des erreurs de stockage, des attentes et des sauvegardes dans `docs/observabilite.md`.
- [X] T086 Achever le passage des tests intégrés et du provisionnement à SQLite. Retirer pgx, les anciennes migrations actives, les références au DSN de recette et les outils PostgreSQL de `go.mod`, `go.sum`, `cmd/coord-server/migrations/`, `tests/integration/`, `docs/developpement.md` et `docs/administration.md`. Documenter les commandes SQLite dans `docs/developpement.md` et les erreurs de reprise dans `docs/reprise.md`. Garder les anciennes preuves dans `docs/recette-incidents.md`.
- [X] T087 Exécuter les tests Go, `-race`, l’intégration sans DSN, Chromium, l’expiration réelle, le redémarrage et la restauration isolée, puis compiler les deux binaires sans CGO selon `specs/001-incident-coordination/quickstart.md`. Reporter les preuves locales SQLite pour SC-001 à SC-006 et les limites dans `docs/recette-incidents.md`.
- [ ] T088 [P] Avec l’exploitation Formance, inventorier tout déploiement et toute donnée PostgreSQL, confirmer le volume exclusif, privé et chiffré, le DNS, le TLS, l’OIDC et la télémétrie isolés, puis fixer la fréquence et la rétention des sauvegardes et les objectifs de reprise dans `docs/exploitation.md`. En présence de données à conserver, documenter et valider le transfert et le retour avant la bascule. Sinon, préparer l’installation SQLite neuve.
- [ ] T089 Sur la livraison SQLite dans le domaine cible, exécuter l’exercice de panne distante de 30 minutes et le redémarrage sur le même volume. Restaurer séparément une sauvegarde et mesurer la perte de données et la durée de reprise. Consigner les preuves Formance dans `docs/recette-incidents.md` selon `specs/001-incident-coordination/quickstart.md`.
- [ ] T090 Sur le même déploiement, vérifier Claude Code, Codex et Gilfoyle avec des données fictives. Pour chaque client, prouver l’appairage, la lecture, la publication, la reprise et la frontière de traitement dans `docs/compatibilite-agents.md` et `docs/recette-incidents.md`.

## Dépendances du lot SQLite

- **Socle** — T063 précède les tests T064 à T074. Préparer et exécuter les tests du socle et des parcours sur le
  point de départ avant le changement de stockage. Raccorder le binaire et les bancs
  dans le même lot que le changement de signatures, puis vérifier les tests des
  parcours concernés.
- **Parcours** — T075 à T077 fournissent le socle commun. US1 précède US2, US3 et US6.
  US4 exerce les états produits par US2 et US3. US5 utilise les attentes de US3 pour
  vérifier les révocations. US6 utilise les droits du socle et l’historique de US1.
  Chaque essai prépare ses propres données.
- **Exploitation** — Écrire T072 avec les tests du réveil et du démarrage. T073 précède
  T084 et T074 précède T085. Les six parcours, T072, T084–T086 et leurs tests précèdent
  T087. T088 peut avancer dès T063 avec l’exploitation. T087 et T088 précèdent T089
  et T090. Les deux exercices cibles et leurs preuves conditionnent l’ouverture aux
  données réelles.
- **Cases historiques** — Reporter la preuve de T084, T085, T088 et T089 dans T047 et
  T057, celle de T089 dans T058, celle de T090 dans T059, puis les preuves T087, T089
  et T090 dans T049. Si l’environnement cible manque, consigner le blocage de recette
  et poursuivre le lot local.

### Travail en parallèle

| Parcours | Exemple après mise en place de la fixture commune |
| --- | --- |
| US1 | Écrire T067 pendant T064–T066, dans les tests des publications et du CLI. |
| US2 | Écrire T068 en parallèle de T069, dans les tests de réservation. |
| US3 | Écrire T069 en parallèle de T070, dans les tests de reprise et d’échéance. |
| US4 | Une fois les états US2 et US3 livrés, exécuter T081 pendant l’inventaire d’exploitation T088. |
| US5 | Écrire T070 en parallèle de T067, dans les tests de révocation et de délégations. |
| US6 | Écrire T071 après la préparation de T068, en parallèle de T070. T068 et T071 partagent le même fichier de tests. |

### Jalons SQLite

Le premier jalon local exerce US1 avec l’identité de test, deux lecteurs et un rejeu.
Le jalon P1 ajoute les réservations et le rattrapage. La livraison du pilote inclut les
six parcours et l’exploitation SQLite. La bascule suit l’inventaire et les exercices
Formance.

## Phase 21: Convergence

- [X] T091 CRITICAL — F14. Rendre la procédure de restauration de `docs/exploitation.md` bloquante dès la première erreur SQL et vérifier avant promotion qu’aucune session, demande d’appairage ni délégation active n’a été récupérée. Faire exécuter la procédure opérateur par la recette de `tests/integration/continuity_test.go`, avec un échec au milieu de l’invalidation et un cas nominal qui refuse l’ancien jeton après démarrage. Sources Constitution III, FR-011–012 et T084 (contradicts).
- [X] T092 CRITICAL — F15. Faire appliquer au provisionnement initial de `docs/administration.md` la validation d’identifiant commune à l’API et au CLI et le filtrage local des secrets du nom d’espace. Identifier l’opérateur habilité et rendre l’audit d’amorçage atomique avec la création et les premiers droits. Tester un identifiant incompatible, une valeur fictive du jeu de contrôle et un échec d’audit, sans insertion partielle ni valeur refusée dans les diagnostics. Sources Constitution III, FR-010, FR-013–014 et T010 (contradicts).
- [X] T093 CRITICAL — F16. Dans `internal/identity/device.go`, vérifier de nouveau la session et le droit de lecture dans la transaction qui lit les détails d’appairage et consigner la lecture attribuée avant de rendre le résultat. Dans `internal/identity/sqlite_test.go` ou `tests/integration/foundation_identity_test.go`, retenir l’écrivain jusqu’à expiration de la session et vérifier qu’aucun détail n’est livré. Vérifier également l’audit de la lecture encore autorisée. Sources Constitution III, FR-012–013, plan des transactions et T066–T077 (partial).
- [X] T094 HIGH — F17. Distinguer une session absente ou expirée d’une indisponibilité SQLite dans la garde des pages de `cmd/coord-server/main.go` et `internal/httpapi/web_threads.go`. Vérifier dans `internal/httpapi/web_threads_test.go` qu’une session valide pendant une contention reçoit HTTP 503 sans redirection OIDC et qu’une session absente conserve le parcours de connexion. Sources FR-011, FR-018 et plan de la contention SQLite (partial).
- [X] T095 HIGH — F18. Instrumenter les accès SQLite de l’identité dans `internal/identity/oidc.go`, `internal/identity/device.go` et `internal/identity/revoke.go`, avec le mécanisme de `internal/coord/telemetry.go`. Mesurer l’acquisition et la transaction et classer les erreurs SQLite avant leur conversion en erreurs publiques. Vérifier les traces et métriques sous contention avec des attributs bornés, exempts d’identifiants, de chemins et de données de requête. Documenter les signaux dans `docs/observabilite.md`. Sources FR-019, plan d’observabilité et T085 (partial).
- [X] T096 HIGH — F19. Ajouter dans `tests/integration/product_it_test.go` et `tests/integration/wait_deadline_test.go` un parcours SQLite où un agent mentionne un autre agent autorisé, qui retrouve la mention et répond. Faire également répondre la personne représentée par le destinataire et un autre agent et vérifier que seule la réponse de l’instance mentionnée résout l’attente. Vérifier le refus d’une mention hors droits. Sources FR-007–008, US3/AC1, SC-003 et T069 (partial).
- [X] T097 MEDIUM — F20. Dans `internal/httpapi/static/thread.js`, fonder les commandes de création et d’administration sur les droits directs de l’espace au moment de la sélection, avec les mêmes protections contre les réponses périmées. Ajouter dans `internal/httpapi/web_state_browser_test.go` le passage de lecture seule à écriture et le retrait des droits, en revenant dans l’espace sans recharger la page. Sources FR-010, FR-012, plan des droits en direct et T081 (partial).
- [X] T098 MEDIUM — F21. Définir dans `docs/exploitation.md` la récupération d’espace après un arrêt brutal de `cmd/coord-server/backup.go`. Vérifier sur un répertoire isolé qu’un instantané interrompu avant publication peut être nettoyé sans supprimer la dernière sauvegarde vérifiée ni un instantané en cours. Sources plan de sauvegarde et T084 (partial).

## Phase 22: Convergence

- [X] T099 CRITICAL — F22. Empêcher le nettoyage des préparations de sauvegarde dans `cmd/coord-server/backup.go` de supprimer la base SQLite active ou ses fichiers associés quand un montage bind expose le même volume sous un autre chemin. Limiter le nettoyage aux préparations du service et éviter toute suppression récursive de chemins imprévus ou montés. Ajouter dans `cmd/coord-server/backup_test.go` une régression avec une source isolée, un alias de montage et un instantané publié à préserver. Exercer aussi les protections sans privilège de montage. Sources Constitution I et III, FR-018, SC-005 et T098 (contradicts).
- [X] T100 HIGH — F23. Dans `internal/coord/resume.go`, éviter qu’une première confirmation `through:"0"` crée une position persistante sans audit avant que l’agent ait reçu une entrée. Préserver la réponse v1 et le caractère idempotent des confirmations répétées. Ajouter dans `tests/integration/product_it_test.go` un cas vérifiant les positions et l’audit avant et après cette demande, puis après une reprise et une confirmation réelles. Sources FR-009, FR-013, modèle de données (audit atomique) et T080 (partial).
- [X] T101 HIGH — F24. Corriger `internal/httpapi/static/thread.js` pour qu’un instantané lu juste avant l’expiration ne laisse pas afficher une tâche réservée jusqu’au prochain lot du fil. Réactualiser l’état à l’échéance, même si une autre réponse du même lot a retardé son affichage, sans déclencher de boucle de requêtes. Ajouter dans `internal/httpapi/web_state_browser_test.go` la régression Chromium avec un fil silencieux et une réponse secondaire retardée. Sources FR-004, US2/AC3, contrat clients et T052 (partial).
- [X] T102 MEDIUM — F25. Dans `docs/exploitation.md` et `docs/administration.md`, intégrer à la procédure de promotion la neutralisation du bloc `[bootstrap]` pour une installation déjà amorcée avant de démarrer la copie restaurée. Exercer dans `tests/integration/continuity_test.go` la restauration d’un instantané antérieur à l’amorçage, avec nouvelle connexion sans recréation de l’espace ou des droits retirés. Sources FR-012, plan de restauration, T091 et T092 (partial).
