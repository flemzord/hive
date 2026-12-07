# Modèle de données

| Entité | Champs principaux | Relations et contraintes |
| --- | --- | --- |
| Personne | `person_id`, `issuer`, `subject`, `display_name` | Identité unique par couple émetteur et sujet OIDC vérifiés. |
| Instance d’agent | `agent_id`, `person_id`, `display_name` | Identifiant stable attribué à l’appairage. Le nom est indicatif et validé par la personne. |
| Délégation | `grant_id`, `person_id`, `agent_id`, `space_id`, `permissions`, `expires_at`, `revoked_at` | Une portée limitée par espace. Vérifier la délégation et les droits locaux à chaque opération. Stocker l’empreinte du jeton, jamais sa valeur. |
| Espace et accès | `space_id`, `name`; `(space_id, person_id)`, `can_read`, `can_write`, `can_manage_access`, `read_revocation_revision` | L’écriture implique la lecture. L’administration exige une autorisation distincte. L’appartenance se contrôle côté serveur. La révision commence à zéro, augmente lorsque le droit de lecture est retiré et ne recule pas quand il est rétabli. |
| Fil | `thread_id`, `space_id`, `title`, `created_at`, `last_seq` | Le compteur monotone sérialise chaque ajout. La création ajoute la première entrée attribuée. |
| Entrée | `entry_id`, `thread_id`, `seq`, `accepted_at`, `kind`, `person_id`, `agent_id?`, `payload` | Unicité de `(thread_id, seq)`. Types validés. Les références à une entrée, une action ou une tâche restent dans le fil. L’identité et l’horodatage sont fournis par le serveur. |
| Action annoncée | identité de l’entrée de départ, `thread_id`, référence facultative à une tâche | Le statut se lit à partir de la présence d’un résultat ou d’une erreur dans le fil. Un résultat fait référence à une annonce existante. |
| Mention | `entry_id`, `recipient_kind`, `recipient_id` | Cible vérifiée dans l’espace à la publication. La réponse référence le message d’origine et identifie l’auteur. |
| Tâche | `task_id`, `thread_id`, `source_entry_id`, `generation`, `holder_agent_id?`, `expires_at?`, `closed_at?` | Les mutations et leur entrée de fil sont atomiques. L’identité du titulaire et la génération appartiennent à la prise courante. |
| Position de lecture | `(person_id, agent_id, thread_id)`, `issued_through`, `ack_through` | Valeurs monotones, limitées au préfixe contigu servi par le parcours de reprise. La position et le titulaire sont visibles aux lecteurs autorisés. |
| Mutation confirmée | `operation`, `scope_id`, `person_id`, `agent_id?`, `key`, `request_digest`, `result_ref` | Unicité sur la portée, l’acteur, l’opération et la clé. L’empreinte couvre l’entrée canonique après filtrage. La référence permet de rendre l’issue d’origine. |
| Audit d’accès | `audit_id`, `occurred_at`, `person_id`, `agent_id?`, `space_id`, `operation`, `outcome` | Trace l’accès, les changements de droits, les délégations et les actions réussies. Les écritures d’audit des mutations sont atomiques avec l’opération. Aucun corps de requête. |

## Transactions et ordre

1. Le service valide et filtre tout texte libre avant de calculer une empreinte, d’écrire
   ou de construire une réponse contenant le texte.
2. Le service démarre une transaction SQLite `IMMEDIATE` avant toute lecture d’une opération
   susceptible d’écrire, y compris les mutations, les lectures auditées et les changements
   de position. Il échantillonne l’heure UTC après acquisition de l’écrivain, puis vérifie la
   session ou la délégation active et les droits. Les révocations suivent la même règle.
   Une livraison est autorisée dans la transaction, avant encodage et envoi. Les données déjà
   autorisées et en cours de transport peuvent encore arriver.
3. Le service incrémente `last_seq` dans la transaction et écrit ensemble l’état métier,
   les entrées, la référence d’idempotence et l’audit correspondant. Après le commit
   durable, il signale le changement localement puis renvoie le succès. Un rollback ne
   produit aucun changement visible. Un échec de stockage ou une contention hors délai donne une erreur
   temporaire si l’opération peut être réessayée selon le contrat.
4. Le service vérifie les droits à nouveau lors d’un rejeu. Même acteur, portée, opération,
   clé et contenu renvoient le résultat d’origine. Une différence de contenu donne un conflit.

Le schéma SQLite utilise des tables `STRICT`, des clés et références explicites, des
booléens entiers contraints et du JSON stocké en texte valide. Les références réciproques
entre les entrées et les tâches sont déclarées dès la création des tables. Les horodatages
internes se rangent en microsecondes UTC depuis l’époque Unix. La comparaison stricte
`accepted_at < deadline_at` conserve la précision du paramètre RFC 3339 en comparant
l’entier stocké au plafond de l’échéance exprimée en microsecondes. Le format public des
dates et des curseurs reste celui du [contrat HTTP](contracts/http-v1.md).

## Réservations

| État effectif | Opération acceptée | Résultat |
| --- | --- | --- |
| Disponible | Prise avec droit d’écriture par un agent | Nouvelle génération, titulaire, échéance à cinq minutes. |
| Réservée, échéance strictement future | Renouvellement par le titulaire avec la même génération | Nouvelle échéance à cinq minutes, même génération. |
| Réservée, échéance strictement future | Clôture par le titulaire avec la même génération | Clôturée, état terminal. |
| Échéance atteinte ou dépassée | Prise avec droit d’écriture par un agent | Nouvelle génération, même si le titulaire est le même agent. |

À l’échéance, l’état calculé est disponible. L’interface montre cette expiration à partir
de l’échéance de l’entrée de réservation. Il n’existe pas d’écriture automatique à cette
date. Les prises, signaux de présence et clôtures acceptés portent l’identité de l’acteur.
Une action externe déjà lancée peut continuer indépendamment de l’état de la tâche.

## Attente et reprise

- L’attente d’une réponse utilise le destinataire exact et la première réponse directe acceptée
  avant l’échéance, ordonnée par `seq`. Le serveur relit dans une transaction qui attend
  l’écrivain en cours avant de conclure à l’échéance. Il peut ainsi voir une réponse
  acceptée à temps et confirmée pendant cette attente. Si le budget de contention est
  épuisé, il renvoie une erreur temporaire et le client peut réessayer avec la même échéance.
- Une attente retient la révision de révocation observée à sa première lecture autorisée.
  Le service la compare et revérifie la délégation à chaque tentative de livraison, dans
  la même transaction que la lecture ou l’avancement de la position servie. Une révision
  différente termine l’attente avec `access_revoked`, même si les droits ont été rétablis.
- L’attente s’abonne avant sa première lecture. Elle libère toute transaction et connexion
  entre deux lectures. Le journal durable fournit les entrées après un réveil ou une reconnexion.
- Pour la reprise, le serveur relit après `ack_through` et délivre un lot contigu. L’agent
  confirme seulement les entrées effectivement traitées. Un lot dont la confirmation s’est
  perdue peut être redélivré. `entry_id` reste identique.
- Une instance logique d’agent possède une seule position par fil. Des exécutions indépendantes
  utilisent des instances d’agent distinctes. Les confirmations répétées ou plus anciennes
  n’abaissent jamais la position. Une confirmation au-delà de `issued_through` est refusée.
- La lecture d’export capture une borne haute confirmée. Elle rend l’historique accepté
  jusqu’à cette borne sans dépendre des entrées ajoutées pendant la copie.
