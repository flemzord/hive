# Recette locale de la coordination d’incidents

Validation sur PostgreSQL 17 isolé, avec deux personnes et deux espaces fictifs.

| Parcours | Résultat observé |
| --- | --- |
| Fil et rejeu | Deux participants consultent le même fil. Le rejeu rend la même entrée avec la même clé, et une clé réutilisée avec un autre contenu est refusée. |
| Réservation | 100 courses à deux agents passent avec `-race`. À la frontière d’expiration, une nouvelle génération bloque les opérations périmées, même pour le même titulaire. À durée réelle, l’essai a passé en 300,17 secondes. |
| Attente et reprise | Le réveil PostgreSQL délivre les nouvelles publications et termine l’attente après révocation. Le rattrapage lit 100 entrées ordonnées. Une réponse arrivée après l’échéance reste dans l’historique. |
| Identité et rendu web | Avec un émetteur synthétique signé, Chromium a ouvert un fil, publié et répondu. Le CLI compilé a obtenu sa délégation via le formulaire du navigateur, puis a publié, repris et exporté. Le navigateur a affiché l’agent et la personne représentée. La révocation dans le navigateur a ensuite bloqué le CLI. |
| Contenu et signaux | Un secret fictif est rejeté sans apparaître dans l’erreur ni dans le fil. Les tests de télémétrie vérifient l’absence des valeurs soumises, des identifiants de ressource et des informations d’authentification. |
| Continuité | La réouverture du service contre la même base a relu une entrée confirmée. Une copie PostgreSQL de recette restaurée séparément a rendu la même entrée, avec son identifiant et sa position. |
| Chronologie | Le navigateur a copié le fil. Le CLI a retrouvé le même ordre, la borne d’export et la réponse humaine. Tous les contenus étaient fictifs. |

Les contrôles locaux couvrent le comportement applicatif. La recette de déploiement
reste à réaliser avec l’émetteur d’entreprise et les environnements approuvés de
Claude Code, Codex et Gilfoyle. Elle inclut la coupure simulée de 30 minutes depuis le
domaine de coordination et la confirmation de la rétention et des objectifs de reprise.

## Vérifications de convergence

- Les tests PostgreSQL verrouillent les transactions de façon contrôlée pour vérifier
  l’ordre des écritures, l’export simultané et les courses à l’échéance d’une réservation.
- Le test de continuité redémarre le binaire du service contre la même base dédiée.
  Le test d’écoute interrompt la connexion dédiée, confirme la sortie de l’attente
  et valide le rattrapage des entrées après rétablissement.
- Chromium actualise l’état d’un fil silencieux, ignore une réponse de rafraîchissement
  ancienne et efface le texte d’une publication refusée dans l’application. Une recette
  séparée, avec l’émetteur synthétique et la base locale, a observé les signaux du
  navigateur pour l’ouverture de fil et la publication.
- L’API JSON des délégations passe les scénarios d’accès, de révocation et de protection
  CSRF. La restauration confirme qu’une valeur fictive refusée n’est pas dans l’archive
  ni dans la chronologie exportée après restauration.

Ces vérifications utilisent les fixtures locales. Les preuves attendues du domaine
cible sont décrites dans le [guide de recette](../specs/001-incident-coordination/quickstart.md#déroulement-dans-le-domaine-cible).

## Vérifications de la phase 11

- Le contrat CLI conserve les codes d’erreur distincts pour une réservation expirée,
  une réservation perdue et une indisponibilité, en renouvellement et en clôture.
- Chromium vérifie la désélection, le retour depuis un fil de l’unique espace et un
  changement d’espace pendant une réponse retardée. Les formulaires ne permettent
  d’envoyer les nouvelles demandes que pour l’espace affiché.
- PostgreSQL 17 confirme qu’une attente déjà ouverte se termine par `access_revoked`
  après un retrait puis un rétablissement du droit de lecture. Une nouvelle attente
  peut recevoir la réponse après le rétablissement.

## Recette SQLite

La recette locale utilise des fichiers temporaires et un émetteur OIDC de test. Les
résultats PostgreSQL ci-dessus constituent la référence historique.

| Critère | Résultat observé |
| --- | --- |
| SC-001 | Les publications concurrentes forment un préfixe contigu et attribué. Après perte de réponse, le rejeu retourne l’entrée d’origine. Un échec de l’audit annule l’entrée, sa position et la clé de rejeu. |
| SC-002 | Cent courses à deux agents passent avec `-race`. À la frontière d’échéance, les opérations de l’ancienne génération échouent. La réservation réelle expire au bout de cinq minutes, puis l’autre agent peut la prendre. |
| SC-003 | Les 100 entrées sont relues dans l’ordre, dont une pendant la reconnexion. La confirmation au-delà du préfixe servi est refusée. Une réponse acceptée avant l’échéance reste admissible lorsque son commit intervient après. |
| SC-004 | Les tests refusent l’accès hors espace et terminent une attente déjà autorisée même après rétablissement du droit. Chromium affiche l’identité de l’auteur, la réponse liée et le texte inerte. Le secret fictif refusé ne figure pas dans l’instantané restauré. |
| SC-005 | Le service refuse un second processus sur le même répertoire. Le redémarrage après SIGKILL préserve les écritures confirmées. Un essai distinct tue le processus immédiatement après le commit, avant le réveil, puis retrouve une seule entrée au rejeu. La sauvegarde en ligne est restaurée dans un répertoire isolé. Le binaire y démarre, refuse le jeton restauré après révocation et lit la position confirmée avec une nouvelle délégation. |
| SC-006 | L’export lors d’une écriture concurrente correspond à sa borne confirmée. Un verrou prolongé renvoie une erreur temporaire. Chromium et l’API présentent la même chronologie. |

`go vet`, les suites Go habituelles et intégrées avec `-race`, les scénarios
Chromium et le test Node de télémétrie passent sur la fixture locale. Les deux binaires
compilent avec `CGO_ENABLED=0`. La recette a aussi reproduit le refus du démarrage sur
un fichier vide et le rejet d’un instantané sans le marqueur d’initialisation attendu.

Restent à relever dans le domaine cible Formance l’inventaire des données PostgreSQL,
les objectifs et mesures de reprise sur le volume cible, la coupure simulée de
30 minutes, et l’appairage des trois clients dans leurs environnements approuvés.

## Vérifications de convergence SQLite

- La recette de restauration exécute la commande `sqlite3` documentée. Une erreur
  intermédiaire ou une suppression ignorée annule l’invalidation. Après une
  restauration réussie, le serveur refuse l’ancien jeton.
- La connexion OIDC du seul sujet désigné amorce l’espace et attribue l’audit dans
  la même transaction. Les valeurs refusées et l’échec de l’audit laissent la base
  sans nouvel espace. Une connexion ultérieure ne rétablit pas des droits retirés.
- La consultation d’un appairage ne rend aucun détail si la session expire dans la
  file SQLite. Une lecture autorisée est auditée. Une page ouverte durant une
  contention renvoie HTTP 503 et conserve la session.
- Le collecteur de test reçoit la trace, le compteur et la durée de contention
  SQLite de l’identité avec des attributs bornés. L’attente d’un agent reçoit
  seulement la réponse de l’instance mentionnée.
- Chromium vérifie la promotion et le retrait des droits lors d’une nouvelle
  sélection d’espace. L’essai de sauvegarde simule une interruption et vérifie que
  la préparation abandonnée est supprimée au déclenchement suivant, avec le
  fichier source et les archives publiées préservés.

Les contrôles suivants couvrent les défauts restants de la recette locale.

- Les tests de nettoyage préservent la source et les fichiers auxiliaires avec
  de vrais montages bind isolés. Les tests sans montage vérifient également le
  refus des répertoires ambigus et des fichiers désignant la source.
- Une confirmation initiale à zéro ne crée aucune position. La reprise et la
  première confirmation effectives sont auditées. Les rejeux gardent la position.
- Chromium vérifie la relecture immédiate d’une réservation qui expire entre la
  lecture et l’affichage, ainsi que l’absence de boucle de relecture.
- La restauration d’une copie antérieure à l’amorçage permet une nouvelle
  connexion OIDC sans rétablir les droits retirés. La configuration de la copie
  a été préparée sans `[bootstrap]`.
