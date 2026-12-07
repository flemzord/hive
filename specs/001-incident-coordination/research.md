# Phase 0 — Choix d’architecture

## R1 — Un service avec une base transactionnelle

- **Décision** — Un seul processus Go actif sur Linux sert l’API JSON et les pages HTML.
  Il utilise SQLite via `database/sql` et le pilote Go `modernc.org/sqlite`. Le CLI
  continue à utiliser l’API. Le fichier réside sur un volume persistant à système de
  fichiers local, contrôlé par Formance.
- **Motif** — Le pilote embarqué préserve la compilation avec `CGO_ENABLED=0` et supprime
  le service de base de données du déploiement. Le pilote et ses dépendances compilées
  restent à maintenir. WAL permet les lectures SQLite en parallèle d’une écriture sur le
  même hôte. Les transactions qui auditent une lecture passent aussi par l’unique écrivain.
- **Alternatives** — PostgreSQL permet plusieurs instances applicatives et davantage de
  concurrence en écriture. Si le pilote exige un basculement automatique ou si l’écrivain
  unique empêche d’atteindre les critères de recette, revoir ce choix. Un broker séparé
  ajouterait une dépendance d’exécution.
- **Validation** — Épingler une version du pilote compatible avec le Go du dépôt qui
  intègre le correctif SQLite du problème de réinitialisation du WAL. Vérifier la
  compilation sans CGO et l’ouverture de la base avec le binaire livré.
- **Sources** — [SQLite WAL et correctif](https://www.sqlite.org/wal.html#the_wal_reset_bug),
  [pilote modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite).

## R2 — Ordre confirmé, rejeu et réservations

- **Décision** — Donner aux transactions qui peuvent écrire une seule connexion dédiée
  et démarrer ces transactions en mode `IMMEDIATE`. Activer WAL, `synchronous=FULL` et
  `foreign_keys=ON`, avec un délai de verrou borné. Vérifier le mode WAL à l’ouverture
  et appliquer les réglages propres à une connexion à chaque ouverture de connexion.
  Autoriser, lire l’horloge UTC du service, muter, attribuer la position et écrire l’audit
  dans la transaction. Confirmer le résultat après commit.
- **Motif** — Une position visible appartient à un préfixe confirmé. Le temps passé à
  attendre l’écrivain compte dans l’expiration des réservations et des délégations.
  Les opérations d’un ancien titulaire vérifient toujours la génération, l’identité et
  l’échéance. L’idempotence et l’audit bénéficient du même commit durable que la mutation.
- **Alternatives** — Une transaction différée qui lit avant d’écrire peut échouer avec
  `SQLITE_BUSY_SNAPSHOT`. Une exclusion Go seule ne garantit ni la cohérence après
  redémarrage ni la coordination avec un autre processus.
- **Sources** — [Transactions SQLite](https://www.sqlite.org/lang_transaction.html),
  [isolation des transactions](https://www.sqlite.org/isolation.html),
  [réglages SQLite](https://www.sqlite.org/pragma.html).

## R3 — Attente et rattrapage

- **Décision** — Réutiliser le réveil local par espace. Abonner l’attente avant sa première
  lecture et publier un signal après chaque commit qui change l’état attendu, y compris
  lors d’une révocation d’accès ou de délégation. Relire le journal et les droits à chaque
  réveil et à l’échéance. Libérer la transaction et sa connexion pendant l’attente HTTP.
- **Motif** — Les signaux ne contiennent aucun message et peuvent être regroupés.
  Le journal durable permet le rattrapage si le processus s’arrête après commit avant
  d’envoyer le signal. Une lecture finale attend la transaction d’une réponse acceptée
  avant l’échéance, dans la limite du budget de contention.
- **Alternatives** — L’interrogation périodique charge inutilement l’outil en incident.
  Un canal WebSocket ou un journal de messages séparé ajoute un protocole ou un stockage.

## R4 — Identité et continuité

- **Décision** — Utiliser l’émetteur OIDC d’entreprise avec Authorization Code et PKCE.
  Pour le CLI, le service fournit une autorisation de terminal de type Device Authorization
  Grant, approuvée dans une session web par l’ingénieur. Le service lie la délégation à une
  instance d’agent identifiée lors de cette approbation et délivre un jeton opaque de
  15 minutes, conservé dans le répertoire d’exécution privé en mémoire du CLI, sans jeton de
  rafraîchissement persistant. À son échéance le CLI
  demande une nouvelle approbation. Les droits locaux par espace sont évalués à chaque
  opération et avant de délivrer le résultat d’une attente.
- **Motif** — L’ingénieur utilise une seule identité, y compris si le CLI fonctionne sur une
  machine distante. L’espace peut attribuer les actions à la personne et à l’instance
  déléguée sans faire confiance à une déclaration dans un message. L’identifiant d’instance
  est attribué par le service et reste stable lors du renouvellement autorisé. Le libellé
  Claude Code, Codex ou Gilfoyle est une information d’affichage approuvée par la personne.
- **Alternatives** — Les clés d’API partagées nuisent à l’attribution et à la rotation.
  OAuth Token Exchange est une option future si l’émetteur la prend en charge. La
  première version ne dépend pas de ce support.
- **Validation de déploiement** — Faire confirmer l’émetteur, l’enregistrement du client et
  sa disponibilité depuis le réseau d’incident. Enregistrer un client public PKCE ou
  utiliser l’authentification asymétrique du client si l’émetteur l’impose. Tester un
  nouvel accès, y compris la délégation, pendant une panne de la production surveillée.
  En cas d’indisponibilité de l’émetteur lui-même, refuser les nouvelles identifications.
- **Sources** — [Identifiants OIDC stables](https://openid.net/specs/openid-connect-core-1_0.html#ClaimStability),
  [OAuth Security BCP](https://www.rfc-editor.org/rfc/rfc9700.html),
  [Device Authorization Grant](https://www.rfc-editor.org/rfc/rfc8628.html).

## R5 — Protection des contenus, visibilité et exploitation

- **Décision** — Les trois agents utilisent un CLI commun à sorties JSON versionnées.
  Les commandes déclarées et leurs résultats restent du texte affiché sans rendu actif.
  Le service vérifie toutes les chaînes libres avec des règles locales versionnées avant
  journalisation, persistance, construction d’une réponse ou notification. Une détection
  ou une erreur du détecteur bloque la publication. Le CLI et l’interface n’incluent
  ni texte envoyé ni jeton dans leurs diagnostics.
- **Motif** — La lecture et la copie se font à partir du même historique filtré.
  Le périmètre du détecteur est testable à partir de valeurs fictives, dont les formats
  prioritaires définis avec l’équipe. Les résultats restent des données sans autorité
  dans le contrat agent.
- **Alternatives** — Un scanner distant enverrait le texte hors de sa frontière de
  confiance. Le filtrage après écriture laisserait la valeur dans la base ou les sauvegardes.
  Trois intégrations natives séparées augmenteraient la maintenance sans changer le contrat.
- **Validation de déploiement** — Séparer l’adresse, le déploiement, la base, ses sauvegardes
  et le chemin de télémétrie de la production diagnostiquée. Vérifier la disponibilité
  de l’émetteur, du DNS et du TLS sur le réseau de coordination. Vérifier aussi les comptes
  d’essai et les règles de détection pendant la recette Formance.
- **Sources** — [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html),
  [OpenTelemetry : données sensibles](https://opentelemetry.io/docs/security/handling-sensitive-data/),
  [permissions Claude Code](https://code.claude.com/docs/en/permissions),
  [autorisations Codex](https://developers.openai.com/codex/agent-approvals-security).

## R6 — Sauvegarde, restauration et bascule

- **Décision** — Produire un instantané cohérent en ligne avec l’API de sauvegarde
  SQLite depuis le processus actif, sur demande de l’opérateur via `SIGUSR1`, vers un
  fichier temporaire privé sur stockage chiffré. Vérifier et synchroniser le fichier
  avant de publier la sauvegarde vers
  un emplacement chiffré dans un domaine de panne distinct. Restreindre l’accès aux
  mêmes opérateurs autorisés que pour le volume actif. Tester la restauration sur
  un répertoire isolé avant toute promotion.
- **Motif** — Une sauvegarde SQLite en ligne intègre les transactions visibles dans
  le journal WAL. Une sauvegarde par étapes permet de borner l’impact sur l’écrivain
  et d’abandonner l’essai si des écritures soutenues empêchent sa progression. Après
  perte du volume, le dernier instantané vérifié fixe la borne des données récupérables.
- **Alternatives** — `VACUUM INTO` produit aussi un instantané valide, avec une opération
  de copie complète à dimensionner. Copier une base à l’arrêt implique une interruption
  de service et la prise en compte du WAL. Le fichier principal seul peut omettre des
  commits lorsque WAL est actif.
- **Bascule** — L’historique du dépôt atteste des fixtures PostgreSQL. Vérifier les
  déploiements et les données avec l’exploitation. Une installation SQLite neuve est
  le chemin prévu si l’inventaire confirme l’absence de données à conserver. Toute donnée
  durable à conserver requiert un plan de transfert et de retour validé avant la bascule.
- **Sources** — [SQLite Online Backup API](https://www.sqlite.org/backup.html),
  [fichiers WAL et persistance](https://www.sqlite.org/wal.html#the_wal_file).
