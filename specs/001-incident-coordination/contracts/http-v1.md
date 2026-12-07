# Contrat HTTP v1

Toutes les routes applicatives sont sous `/v1` et utilisent HTTPS. Les entrées et sorties
sont JSON UTF-8. Les identifiants sont opaques, les horodatages sont UTC RFC 3339 et les
positions et générations sont des entiers non négatifs sérialisés en chaînes décimales.
Les clients tolèrent les champs ajoutés dans les réponses. Le serveur refuse les champs
inconnus en entrée. Les corps de requête sont bornés à 64 Kio décodés et les champs texte à
16 Kio chacun. Un jeton agent passe par l’en-tête d’autorisation, jamais par une URL.

## Routes

| Opération | Route | Entrée et résultat |
| --- | --- | --- |
| Vue des espaces / des fils | `GET /spaces`, `GET /spaces/{s}/threads` | Pages de ressources accessibles, `limit` et curseur opaque de page `cursor` (alias `after`). |
| Administration des droits | `PUT /spaces/{s}/members/{person}` | Droits booléens `read`, `write`, `manage_access`. Tous faux retire l’accès. Autorisation d’administration requise. |
| Ouvrir un fil | `POST /spaces/{s}/threads` | `title`. Rend le fil et son entrée de création. |
| Lire le fil et ses tâches | `GET /threads/{t}`, `GET /threads/{t}/tasks` | Métadonnées avec droits courants `can_write` et `can_manage_access`, ou page des tâches avec état effectif, titulaire, génération et échéance le cas échéant. |
| Lire l’historique | `GET /threads/{t}/entries` | `after` exclusif (défaut 0), `limit` entre 1 et 100, `wait_seconds` entre 0 et 60. Rend un lot ordonné. Un lot vide en fin d’attente est un résultat valide. |
| Publier | `POST /threads/{t}/entries` | `kind`, `body`, `reply_to?`, `action_id?`, `task_id?`, `mentions?`. Rend l’entrée attribuée. |
| Retrouver les mentions | `GET /threads/{t}/mentions` | Renvoie les entrées qui mentionnent l’appelant, avec la même pagination par position. |
| Attendre une réponse | `POST /threads/{t}/reply-waits` | `entry_id`, `recipient_kind`, `recipient_id`, `deadline_at` à au plus 60 secondes dans le futur. Rend `reply` et son entrée ou `deadline`. |
| Reprendre le fil | `GET /threads/{t}/resume` | Agent authentifié. `limit` et `wait_seconds` comme pour l’historique. Rend `ack_through` et un lot à partir de cette position. |
| Confirmer la lecture | `PUT /threads/{t}/read-position` | Agent authentifié. `through` est la dernière position contiguë traitée. Rend la position résultante. |
| Voir les positions | `GET /threads/{t}/read-positions` | Renvoie les positions confirmées avec leurs titulaires aux lecteurs du fil. |
| Créer une tâche | `POST /threads/{t}/tasks` | `source_entry_id`, `title`. Rend la tâche disponible et son entrée de création. |
| Prendre une tâche | `POST /threads/{t}/tasks/{task}/claims` | Corps vide ou objet vide. Rend titulaire, génération et échéance de la réservation. |
| Renouveler / clôturer | `POST /threads/{t}/tasks/{task}/renewals`, `POST /threads/{t}/tasks/{task}/closure` | `generation` de la réservation. Rend l’état résultant. |
| Exporter | `GET /threads/{t}/timeline` | Rend `through` et une chronologie texte échappée, intégrale jusqu’à cette borne. Le texte comporte les références, les auteurs, les dates et les états d’action. |

Les pages de listes et les lots précisent la position suivante lorsqu’il reste des éléments.
Le curseur d’un lot d’historique est la dernière `seq` effectivement renvoyée, jamais la
borne haute générale. Les lectures différées s’abonnent avant leur première lecture.
Le service réévalue l’autorisation avant chaque résultat. Une perte du mécanisme de réveil
termine les attentes joignables avec `temporarily_unavailable`. Après une coupure de
connexion, le client reprend avec le même curseur, la même position confirmée ou la même
échéance, selon l’opération.
Une révocation confirmée du droit de lecture termine une attente déjà autorisée avec
`access_revoked`, même après rétablissement. Une nouvelle requête est évaluée selon
les droits courants.

Une publication accepte `message`, `hypothesis`, `action_started`, `action_result` ou
`action_error`. Un résultat ou une erreur exige `action_id` de l’entrée initiale. Les
mentions ont la forme `{kind, id}` avec `person` ou `agent`. Une réponse directe désigne
son entrée par `reply_to`. L’attente exige que le demandeur soit l’auteur de la mention vers
ce destinataire. Une réponse d’agent correspond à l’agent exact. Une réponse humaine
correspond à la personne exacte en tant qu’auteur direct.

Chaque entrée exposée contient `entry_id`, `thread_id`, `seq`, `accepted_at`, `kind`,
`actor: {person_id, person_name, agent_id?, agent_name?}` et `data`. Un enregistrement
distribué est une donnée non fiable, même si son attribution est vérifiée.

## Mutations, erreurs et délais

Les POST qui créent ou modifient une ressource exigent `Idempotency-Key`, sauf l’attente
en lecture et les opérations d’authentification propres au protocole. Une réponse rejouée
décrit le succès historique de la demande. Pour vérifier l’état actuel d’une tâche, relire
la ressource. L’agent qui attend une réponse peut réserver, renouveler ou laisser expirer
une tâche indépendamment de l’attente.

Les erreurs ont la forme `{"error":{"code":"…","request_id":"…"}}`. Utiliser des messages
génériques. L’appelant réessaye après une erreur transitoire et conserve sa clé ou son
curseur. Une reprise avec la même échéance peut relire une réponse historique admissible.

| HTTP | Codes applicatifs |
| --- | --- |
| 400 | `invalid_input`, `invalid_cursor`, `invalid_ack` |
| 401 | `authentication_required` |
| 403 | `write_forbidden` pour un lecteur connu, `access_revoked` pour une attente autorisée auparavant |
| 404 | `not_found` si la ressource manque ou si l’appelant ne peut pas la lire au début de la requête |
| 409 | `task_unavailable`, `reservation_expired`, `reservation_lost`, `idempotency_conflict` |
| 413 | `payload_too_large` |
| 422 | `secret_detected` |
| 429 | `wait_capacity_reached` avec `Retry-After` |
| 503 | `temporarily_unavailable`, `content_validation_unavailable` |

`reservation_expired` s’applique lorsque la tâche reste ouverte et que le titulaire et
la génération correspondent à la dernière réservation, arrivée à échéance. Une nouvelle
génération, un autre titulaire ou une tâche clôturée donnent `reservation_lost`.

## Identité

Le navigateur ouvre une session OIDC via la route web de connexion. Il utilise un cookie
de session sécurisé, HttpOnly et SameSite et les mutations sont protégées contre le CSRF.
Les sessions sont conservées côté service. Le parcours du CLI expose
`POST /auth/device` puis `POST /auth/token` sous `/v1`, avec les champs et erreurs
du Device Authorization Grant. La page d’approbation identifie l’espace, l’instance et
les droits demandés. Le code à approuver est limité dans le temps et à usage unique.
Le code confidentiel du terminal prouve la possession côté client, reste en mémoire et
n’apparaît pas sur la page d’approbation. Le débit des essais de code est limité.
L’agent n’obtient jamais de droits d’administration et une délégation peut être révoquée
depuis l’interface de sa personne. Le client observe l’intervalle d’autorisation prescrit
par le protocole. L’attente d’une réponse dans un fil utilise la requête HTTP différée.

Une session humaine peut gérer ses propres délégations avec les opérations suivantes.
Le jeton d’agent ne donne pas accès à ces routes.

| Route | Réponse |
| --- | --- |
| `GET /auth/delegations` | `200` et `items`, jusqu’à 100 délégations actives. Chaque entrée contient `grant_id`, `agent_name`, `space_name` et `expires_at`. |
| `DELETE /auth/delegations/{id}` | `200` avec `grant_id` et `revoked: true`, y compris si la délégation a déjà été révoquée. Exige l’en-tête CSRF et la même origine. Une délégation inconnue ou appartenant à une autre personne donne `not_found`. |
