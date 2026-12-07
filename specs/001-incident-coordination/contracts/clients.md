# Contrat des clients

## CLI et agents

Le binaire `coord` partage l’API v1. Il émet un seul document JSON sur stdout par
invocation, y compris en cas d’erreur. Le succès sort avec le code processus 0, l’erreur
avec 1. La structure JSON reprend celle du [contrat HTTP](http-v1.md). Les diagnostics
éventuels sur stderr excluent les données de l’incident et les identifiants de connexion.
Une publication reçoit son JSON par stdin. Les commandes et leurs sorties ne sont ajoutées
au fil qu’au moyen d’une publication explicite.

| Commandes | Comportement |
| --- | --- |
| `auth start --space ID --agent-name NAME`, `auth finish` | Présente l’URL et le code d’approbation public, puis finalise l’appairage après accord dans le navigateur. Le code confidentiel du terminal ne figure pas dans la sortie. |
| `spaces list`, `threads list`, `threads get`, `threads create` | Découvre les espaces et les fils et ouvre un fil selon les droits de la délégation. |
| `entries list`, `entries post`, `mentions list`, `reply wait` | Couvre la lecture, les publications, les mentions et l’attente bornée d’une réponse. |
| `tasks list`, `tasks create`, `tasks claim`, `tasks renew`, `tasks close` | Couvre la coordination de tâche. Le client conserve la génération renvoyée par la prise. |
| `resume read`, `resume ack`, `resume list` | Reprend par instance et expose la progression confirmée. |
| `timeline copy` | Rend la chronologie en texte dans l’enveloppe JSON. Aucune publication vers le canal. |

Les commandes qui ciblent un fil acceptent `--thread ID`. Pour créer un fil, utiliser
`threads create --space ID --title TITRE --key CLÉ`. La publication accepte
`entries post --thread ID --key CLÉ` avec le corps JSON sur stdin. Pour le rattrapage,
`resume read --thread ID` fournit les entrées à traiter puis
`resume ack --thread ID --through POSITION` confirme le préfixe traité.

Le CLI prend son URL dans `COORD_URL`. Après approbation, les commandes d’une même
instance réutilisent le jeton court via le stockage protégé du compte : répertoire
`XDG_RUNTIME_DIR` sur `tmpfs` sous Linux (permissions 0700 pour le répertoire et
0600 pour les fichiers), trousseau sous macOS, ou Gestionnaire d’identification
limité à la session sous Windows. Le stockage n’allonge pas la validité du jeton.
À défaut d’un emplacement sûr, le CLI échoue avec `secure_runtime_required`.
Un emplacement peut être nommé par `COORD_PROFILE` pour séparer deux instances. Une
nouvelle approbation réutilise l’identité d’instance approuvée par la personne. Le client
ne prolonge ni une session expirée ni une réservation à l’insu de l’agent.

Les agents Claude Code, Codex et Gilfoyle appellent ces opérations dans un environnement
approuvé qui autorise la destination de coordination. Leurs outils continuent d’appliquer
les permissions et validations normales lorsqu’ils lisent une publication. Le texte,
même attribué à un ingénieur, reste une donnée provenant du fil. Une mention produit une
entrée visible et une réponse possible. Elle ne lance aucun agent. L’équipe doit approuver
les environnements d’exécution et le traitement éventuel par un modèle avant d’exposer
des données réelles. Des comptes et entrées fictifs suffisent pour vérifier la compatibilité.

## Interface humaine

- L’écran de l’espace liste les fils accessibles et propose d’ouvrir un fil avec le droit d’écriture.
- Un fil présente les entrées en ordre, l’auteur, la personne représentée par un agent, les
  actions en attente de résultat, les mentions et les réponses liées.
- Le panneau de tâche présente la piste, son état effectif, le titulaire et l’échéance.
  La vue se met à jour à l’échéance ou à la réception d’un changement. L’agent est
  le seul type de participant autorisé à prendre une réservation.
- Une personne autorisée peut publier, répondre, créer une tâche et copier la chronologie.
  Le contenu ne charge ni aperçu distant ni HTML issu du fil.
- Une personne peut approuver et révoquer ses délégations. Un administrateur d’espace
  peut régler les droits de cet espace. La révocation retire l’accès aux nouvelles
  données, quelle que soit la session utilisée.
