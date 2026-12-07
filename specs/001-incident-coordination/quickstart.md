# Guide de recette

Les commandes ci-dessous définissent les points d’entrée de la livraison. Le dépôt ne
contient à ce stade que les artefacts de conception.

## Préparer l’environnement

1. L’opérateur démarre un PostgreSQL 17 dédié à la recette et un émetteur OIDC de test.
2. L’opérateur provisionne deux comptes fictifs, un espace d’incident et un espace témoin
   inaccessible à l’un des comptes. Il fournit la configuration de test hors du dépôt,
   sans utiliser de données ni de jetons d’incident.
3. Le développeur compile et lance les binaires avec ces services disponibles. Les tests
   locaux utilisent `COORD_TEST_DATABASE_URL` et leurs identités de test. Lancer le service
   de recette avec les paramètres documentés pour PostgreSQL, OIDC et l’adresse HTTPS.

```sh
go test ./...
go test -race ./...
go test -tags=integration -count=1 ./tests/integration/...
go build -o ./bin/coord-server ./cmd/coord-server
go build -o ./bin/coord ./cmd/coord
./bin/coord-server serve --config /etc/coord/recette.toml
```

Le réviseur vérifie que les tests d’acceptation ont d’abord échoué pour la raison
attendue. Les tests intégrés pilotent les courses à l’aide de barrières et contrôlent
l’horloge pour tester la frontière exacte. Voir les [contrats clients](contracts/clients.md).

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
| Attente et reprise, FR-007–009 et SC-003 | Le test publie une réponse avant l’attente, puis une pendant l’attente. Il couvre l’échéance seule, une réponse tardive, un signal perdu par déconnexion et 100 entrées écrites pendant l’absence et la reprise. Il perd une confirmation de lecture, puis se reconnecte avec la même instance. | L’agent retrouve toutes les positions depuis sa confirmation et déduplique avec les ID stables. L’appelant attend sans requêtes régulières. Une réponse tardive reste lisible dans le fil. |
| Visibilité et droits, FR-010–013 et SC-004 | Depuis le navigateur, deux ingénieurs lisent et répondent. Le test compare la vue web et celle de l’agent. Il essaie la lecture d’un espace interdit, l’écriture en lecture seule et révoque le droit de lecture pendant une attente. Un agent tente aussi de déclarer un autre auteur dans sa publication. | Les vues partagent l’ordre et les attributions. Les droits bloquent les actions interdites. Après la révocation, la réponse encore non autorisée n’est pas délivrée. La publication ne peut pas usurper un auteur. |
| Contenu non fiable, FR-014–015 et SC-004 | Le test soumet les valeurs fictives correspondant aux formats documentés dans le titre, le corps et un résultat. Il soumet aussi du texte qui se présente comme une instruction. | Refus générique du secret, aucune valeur dans les réponses, l’historique, les signaux, les journaux ou la sauvegarde. Le texte accepté reste inerte et le client continue d’appliquer ses permissions. |
| Continuité, FR-017–019 et SC-005 | Sur un environnement de recette isolé, l’opérateur coupe l’accès à une production simulée pendant 30 minutes. Les participants ouvrent de nouvelles sessions et délégations d’essai, publient et réservent. L’opérateur redémarre la coordination avec le stockage durable et restaure séparément une sauvegarde dans une base de recette isolée. | Les parcours fonctionnent durant la coupure. Après redémarrage, toutes les entrées confirmées réapparaissent dans le même ordre. La restauration restitue les données présentes à la date de la sauvegarde. Les traces et métriques des opérations sont lisibles sans charges utiles. |
| Chronologie, FR-016 et SC-006 | L’ingénieur sélectionne la copie du fil puis compare sa chronologie aux entrées jusqu’à la borne indiquée. Il la colle dans un canal de test autorisé. | La copie prend moins de deux minutes. Elle contient les auteurs, l’ordre, les horodatages et les liens attendus. |
| Clients cibles | L’ingénieur installe le CLI dans les environnements approuvés de Claude Code, Codex et Gilfoyle. Pour chaque client il approuve une délégation, publie une entrée fictive puis reprend sa lecture. | Les trois clients utilisent les mêmes codes et sorties. Le périmètre réseau et la frontière de traitement sont vérifiés avant l’usage de données réelles. |

Pour l’exercice de déploiement, l’opérateur relève aussi les dépendances DNS, TLS et
identité vues depuis le domaine de coordination. Le résultat de cet exercice et les
décisions de rétention et de restauration conditionnent l’ouverture en production.

Les résultats de la [recette locale](../../docs/recette-incidents.md) distinguent
les contrôles réalisés sur les fixtures des vérifications du déploiement Formance.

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
