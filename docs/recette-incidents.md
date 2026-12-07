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
