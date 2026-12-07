# Phase 0 — Choix d’architecture

## R1 — Un service avec une base transactionnelle

- **Décision** — Un service Go sur Linux sert l’API JSON et les pages HTML. PostgreSQL est
  l’unique stockage durable et relaie les signaux de réveil. Un CLI Go utilise la même API.
- **Motif** — Les écritures concurrentes, les preuves d’attribution et la reprise après
  redémarrage partagent une transaction. Le stockage, la sauvegarde et la restauration
  utilisent des outils standards. Go permet de livrer deux exécutables sans environnement
  d’exécution distinct pour l’interface web.
- **Alternatives** — SQLite simplifie l’installation locale, mais lie la persistance au
  stockage du service et demande un choix supplémentaire pour l’isolation et la restauration
  en exploitation. Redis ou un broker séparé ajouterait un second état à maintenir.

## R2 — Ordre confirmé, rejeu et réservations

- **Décision** — Sérialiser les mutations d’un fil par verrou transactionnel sur sa ligne,
  puis attribuer les positions d’historique dans cette transaction. Conserver les clés
  d’idempotence des mutations confirmées. Chaque acquisition incrémente la génération de
  réservation. Les opérations du titulaire comparent génération, identité et échéance.
  Conserver `fsync` et `synchronous_commit` activés pour les écritures confirmées.
- **Motif** — Une position publiée ne précède jamais une entrée de position inférieure
  encore susceptible d’être confirmée. L’heure de la base, lue après acquisition du verrou,
  décide de l’expiration. Une réservation ancienne ne retrouve pas de validité après reprise.
- **Alternatives** — Les séquences PostgreSQL seules ne suivent pas l’ordre de validation
  des transactions. Une exclusion en mémoire ne survit pas à un redémarrage.
- **Sources** — [Verrous PostgreSQL](https://www.postgresql.org/docs/17/explicit-locking.html),
  [fonctions de séquence](https://www.postgresql.org/docs/17/functions-sequence.html),
  [fonctions d’horloge](https://www.postgresql.org/docs/17/functions-datetime.html),
  [durabilité des commits](https://www.postgresql.org/docs/17/runtime-config-wal.html#GUC-SYNCHRONOUS-COMMIT).

## R3 — Attente et rattrapage

- **Décision** — Garder une requête HTTP ouverte jusqu’au résultat ou à son échéance.
  Après la mise en écoute PostgreSQL, enregistrer le réveil local avant la première lecture.
  À chaque réveil, relire les entrées et les droits en base. Une coupure de la connexion
  d’écoute termine les attentes avec une erreur temporaire récupérable.
- **Motif** — La base reste la source de vérité. Les signaux ne contiennent aucun message.
  La même position confirmée sert pour la lecture, la reprise et la transition vers l’attente.
- **Alternatives** — L’interrogation périodique charge inutilement l’outil en incident.
  Un canal WebSocket ou un journal de messages séparé ajoute un protocole ou un stockage.
- **Sources** — [Initialisation de LISTEN](https://www.postgresql.org/docs/17/sql-listen.html),
  [livraison transactionnelle de NOTIFY](https://www.postgresql.org/docs/17/sql-notify.html).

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
  de l’émetteur, du DNS et du TLS sur le réseau de coordination. Les comptes d’essai,
  règles de détection et preuves d’exercice sont des critères de recette, pas des
  capacités d’infrastructure déjà vérifiées.
- **Sources** — [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html),
  [OpenTelemetry : données sensibles](https://opentelemetry.io/docs/security/handling-sensitive-data/),
  [permissions Claude Code](https://code.claude.com/docs/en/permissions),
  [autorisations Codex](https://developers.openai.com/codex/agent-approvals-security).
