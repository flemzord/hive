# Guide de recette

Ce guide décrit la recette SQLite. Les essais locaux utilisent des identités et des
données fictives. Les preuves du déploiement cible sont relevées avec Formance.

## Préparer l’environnement

1. L’opérateur prépare un répertoire privé sur volume persistant pour la recette du
   service et démarre un émetteur OIDC de test. Chaque test intégré crée son propre
   fichier SQLite dans un répertoire temporaire.
2. L’opérateur provisionne deux comptes fictifs, un espace d’incident et un espace témoin
   inaccessible à l’un des comptes. Il fournit la configuration de test hors du dépôt,
   sans utiliser de données ni de jetons d’incident.
3. Le développeur compile et lance les binaires avec le fichier TOML de recette.
   L’opérateur configure `database_path`, `backup_directory`, OIDC et l’adresse
   HTTPS selon le [contrat de stockage](contracts/storage.md).

```sh
go test ./...
go test -race ./...
go test -race -tags=integration -count=1 ./cmd/coord-server ./tests/integration/...
CGO_ENABLED=0 go build -o ./bin/coord-server ./cmd/coord-server
CGO_ENABLED=0 go build -o ./bin/coord ./cmd/coord
./bin/coord-server init-db --config /etc/coord/recette.toml
./bin/coord-server serve --config /etc/coord/recette.toml
```

Le réviseur vérifie que les tests d’acceptation ont d’abord échoué pour la raison
attendue. Les tests intégrés pilotent les courses à l’aide de barrières et contrôlent
l’horloge pour tester la frontière exacte. Voir les [contrats clients](contracts/clients.md).
Le [guide de développement](../../docs/developpement.md) donne les commandes séparées
pour l’expiration réelle et Chromium.

## Vérifier un premier fil

L’opérateur renseigne `COORD_URL` avec l’adresse HTTPS de recette, `COORD_TEST_SPACE_ID`
avec l’espace fictif et `COORD_TEST_RUN_ID` avec un identifiant inédit pour cet essai.
L’ingénieur exécute la première commande, approuve le code dans le navigateur, puis
exécute les deux commandes suivantes.

```sh
export COORD_PROFILE=recette-agent-a
./bin/coord auth start --space "$COORD_TEST_SPACE_ID" --agent-name Agent-A
./bin/coord auth finish
./bin/coord threads create --space "$COORD_TEST_SPACE_ID" \
  --title "Exercice incident" --key "${COORD_TEST_RUN_ID}-fil"
```

L’ingénieur renseigne `COORD_TEST_THREAD_ID` avec l’identifiant du fil renvoyé et publie
une hypothèse fictive. Le rattrapage doit rendre l’ouverture du fil et l’hypothèse
attribuées au profil approuvé.

```sh
printf '%s\n' '{"kind":"hypothesis","body":"La hausse de latence suit le changement de version."}' |
  ./bin/coord entries post --thread "$COORD_TEST_THREAD_ID" --key "${COORD_TEST_RUN_ID}-hyp"
./bin/coord resume read --thread "$COORD_TEST_THREAD_ID"
```

## Parcours de recette

| Scénario | Action de recette | Résultat attendu |
| --- | --- | --- |
| Fil partagé, FR-001–003 et SC-001 | Deux ingénieurs ouvrent le fil et approuvent chacun un agent. Les agents publient deux hypothèses, deux actions et un résultat. Le test perd la confirmation d’une publication et la rejoue avec la même clé. | Tous les lecteurs voient la même suite, un résultat inconnu et une seule entrée pour l’opération rejouée. Deux publications de même texte avec deux nouvelles clés restent distinctes. Les ingénieurs identifient les responsables et le résultat manquant en moins d’une minute. |
| Concurrence et expiration, FR-004–006 et SC-002 | Le test lance 100 prises simultanées à deux agents. Il vérifie une échéance réelle de cinq minutes, puis les courses à l’échéance entre reprise, renouvellement et clôture. Il rejoue une clôture d’ancienne génération après une nouvelle prise du même agent. | Un seul titulaire à chaque course. Les opérations sur l’ancienne génération échouent et la clôture valide reste terminale. |
| Attente et reprise, FR-007–009 et SC-003 | Le test publie une réponse avant l’attente, puis une pendant l’attente. Il couvre l’échéance seule, une réponse tardive et une réponse acceptée avant l’échéance dont le commit intervient après. Il perd une confirmation de lecture et écrit 100 entrées pendant l’absence et la reprise, puis se reconnecte avec la même instance. | L’agent retrouve toutes les positions depuis sa confirmation et déduplique avec les ID stables. L’appelant attend sans requêtes régulières et reçoit la réponse acceptée à temps. Une réponse tardive reste lisible dans le fil. |
| Visibilité et droits, FR-010–013 et SC-004 | Depuis le navigateur, deux ingénieurs lisent et répondent. Le test compare la vue web et celle de l’agent. Il essaie un espace interdit et l’écriture en lecture seule. Pendant une attente, il révoque puis rétablit le droit de lecture entre deux vérifications. Un agent tente aussi de déclarer un autre auteur. | Les vues partagent l’ordre et les attributions. Les droits bloquent les opérations interdites. L’attente initiale se termine avec `access_revoked`, même après rétablissement. Une nouvelle attente évalue les droits courants. La publication reste attribuée à l’auteur authentifié. |
| Contenu non fiable, FR-014–015 et SC-004 | Le test soumet les valeurs fictives correspondant aux formats documentés dans le titre, le corps et un résultat. Il soumet aussi du texte qui se présente comme une instruction. | Refus générique du secret, aucune valeur dans les réponses, l’historique, les signaux, les journaux ou la sauvegarde. Le texte accepté reste inerte et le client continue d’appliquer ses permissions. |
| Contention et chronologie, FR-016 et SC-006 | Le test suspend un écrivain avant commit et lance un export audité. Il relâche le verrou après commit, après rollback et après dépassement du budget, dans des essais distincts. L’ingénieur copie ensuite le fil dans un canal de test autorisé. | L’export livré correspond à un préfixe confirmé, avec l’attribution et les horodatages. Après épuisement du délai, il renvoie une erreur temporaire. Lors de l’exercice utilisateur, la copie prend moins de deux minutes. |
| Arrêt et réveil, FR-007–009 et FR-017 | Le test arrête le processus entre commit et réveil, le relance sur le même fichier et reprend avec la même position et la même clé de publication. Il essaie aussi de démarrer un deuxième processus tant que le premier est actif, puis de démarrer sans la base attendue. | Le rattrapage retrouve l’entrée commise et le rejeu renvoie le résultat d’origine sans nouvelle entrée. Le second processus échoue avant de modifier la base. Un démarrage ordinaire sans base échoue. |
| Sauvegarde et restauration, FR-017–019 | L’opérateur lance `coord-server backup --config <fichier>` pendant des publications et attend la confirmation de sauvegarde. Il restaure l’instantané vérifié sur un volume isolé selon le contrat de stockage. | La copie présente un état cohérent, avec les positions, générations et audits de sa borne. Les contrôles d’intégrité et d’accès précèdent la réouverture. Les traces et métriques restent sans charges utiles. |
| Continuité Formance, FR-017–019 et SC-005 | L’opérateur applique la coupure de production simulée de 30 minutes décrite ci-dessous. | Les parcours restent disponibles pendant la coupure distante. Après le redémarrage de la coordination, les entrées confirmées réapparaissent dans le même ordre. |
| Clients cibles | L’ingénieur installe le CLI dans les environnements approuvés de Claude Code, Codex et Gilfoyle. Pour chaque client il approuve une délégation, publie une entrée fictive puis reprend sa lecture. | Les trois clients utilisent les mêmes codes et sorties. Le périmètre réseau et la frontière de traitement sont vérifiés avant l’usage de données réelles. |

Pour l’exercice de déploiement, l’opérateur relève aussi les dépendances DNS, TLS et
identité vues depuis le domaine de coordination. Le résultat de cet exercice et les
décisions de rétention et de restauration conditionnent l’ouverture en production.

Les résultats de la [recette locale PostgreSQL](../../docs/recette-incidents.md) servent
de référence historique. Consigner les résultats SQLite, puis ceux du déploiement
Formance, dans le compte rendu de recette.

### Déroulement dans le domaine cible

1. L’exploitant identifie la production **simulée** dont l’accès sera interrompu, les
   dépendances du domaine de coordination et les deux comptes d’essai. Il relève
   les preuves attendues dans la [fiche d’exploitation](../../docs/exploitation.md).
2. Les deux ingénieurs ouvrent un fil fictif, associent deux agents d’essai et
   conservent une session déjà ouverte. Ils enregistrent l’identifiant et la
   position de chaque publication dont le service a confirmé l’écriture.
3. L’exploitant lance une coupure de 30 minutes vers cette production simulée depuis
   le domaine cible. Les ingénieurs ouvrent une nouvelle session OIDC et une
   nouvelle délégation. Ils lisent, publient et attribuent des pistes avec les
   sessions nouvelles et existantes pendant la coupure.
4. L’exploitant redémarre la coordination avec la même base durable. Les ingénieurs
   vérifient que toutes les entrées précédemment confirmées gardent leur identifiant,
   leur position et leur auteur, puis exécutent le contrôle des trois environnements
   agents décrit dans [la procédure de compatibilité](../../docs/compatibilite-agents.md).
5. L’exploitant consigne l’intervalle de coupure, les preuves OIDC, les résultats
   obtenus et les limites dans [le compte rendu](../../docs/recette-incidents.md).
6. Dans un exercice séparé, l’exploitant restaure un instantané sur un volume isolé
   et mesure la durée de reprise et l’écart entre l’état restauré et le dernier état
   confirmé avant la perte simulée du volume.
