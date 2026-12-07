# Implementation Plan: Coordination des incidents

**Branch**: `main` (Git) | **Date**: 2026-12-07 | **Spec**: [spec.md](spec.md)

**Input**: `specs/001-incident-coordination/spec.md` (identifiant Spec Kit `001-incident-coordination`)

## Summary

Un ingénieur ouvre un fil d’incident et ses agents y partagent leurs observations, se
répartissent les pistes et reprennent après une pause. Un service Go fournit l’API et
l’interface web. SQLite conserve un historique ordonné et rend les réservations exclusives.
Le service réveille les attentes après commit. Un CLI partagé couvre les trois agents cibles. La copie de la
chronologie vers le canal d’équipe reste manuelle.

Ce plan part de la livraison PostgreSQL dans le commit `02b2f44`. Il définit le passage
à SQLite sur la fonctionnalité existante, avec les mêmes parcours et contrats HTTP et CLI.

## Technical Context

**Language/Version**: Go 1.26, HTML rendu côté serveur avec JavaScript natif pour le suivi du fil.

**Primary Dependencies**: Bibliothèque standard Go pour HTTP, CLI, rendu et `database/sql`.
Pilote `modernc.org/sqlite` sans CGO. Client OIDC pour valider l’identité d’entreprise. SDK
OpenTelemetry pour les traces et métriques vers le collecteur Formance. Détecteur de secrets
local fondé sur les formats documentés. L’émetteur OIDC, l’ingress TLS et le volume persistant
assurent l’accès et le stockage. La télémétrie reste hors du chemin critique.

**Storage**: SQLite en WAL sur un volume persistant chiffré, attaché en exclusivité
à l’hôte actif. Un verrou de processus protège le même répertoire sur cet hôte.
Les commits confirmés survivent au redémarrage sur le même volume sain. En cas de perte
du volume, la restauration repart du dernier instantané vérifié. Voir le
[contrat d’exploitation du stockage](contracts/storage.md).

**Testing**: Tests Go et tests d’intégration sur de vrais fichiers SQLite temporaires avec
émetteur de test.
Écrire les scénarios avant le code et constater leur échec attendu. Utiliser des barrières
explicites pour les courses et une horloge contrôlée pour les tests de frontière, avec un essai
supplémentaire à durée réelle. Exécuter aussi les tests avec le détecteur de courses de Go.
Une lecture auditée peut attendre l’écrivain en cours avant de livrer son résultat, y compris
pour la chronologie. Adapter les barrières de test et vérifier la borne confirmée après
commit ou annulation, ainsi que l’erreur temporaire après épuisement du délai de contention.

**Target Platform**: Le serveur et le CLI fonctionnent sous Linux, macOS et Windows.
Le déploiement du pilote reste sur Linux, sur une infrastructure contrôlée par Formance
dans un domaine de panne distinct de la production surveillée. Navigateurs d’entreprise
et terminaux agents.

**Project Type**: Service web, API HTTPS JSON versionnée et client CLI dans un module Go.

**Performance Goals**: Cibles SC-001 à SC-006 de la spécification. Au moins 100 entrées
rattrapées sans trou et 100 courses de réservation à deux agents durant la recette.

**Constraints**: Historique lisible et attribué, réservations de cinq minutes, droits en direct
et contenus non fiables. TLS et collecte sans charges utiles. La fenêtre de déploiement
suppose un émetteur joignable pendant une panne de production. Aucun accès hors de la
frontière de traitement approuvée par Formance pour des données réelles.

**Scale/Scope**: Pilote interne centré sur les incidents et trois clients agents. Une instance
active, avec interruption lors d’un redémarrage, et un plafond configurable d’attentes
simultanées. Avant les données réelles, l’exploitation fixe la taille du volume, la rétention,
la fréquence des sauvegardes, la perte maximale de données et la durée de reprise admissibles
en cas de perte du volume. La recette mesure ces deux dernières valeurs.

## Constitution Check

| Principe | Vérification du plan et du design | Preuve attendue à la recette |
| --- | --- | --- |
| I. Simplicité | Un service, un fichier SQLite et un CLI. La [recherche](research.md) motive le pilote, l’écrivain unique et le réveil local. | Démarrage, refus d’un deuxième processus, exercice de panne et restauration. |
| II. Agents et humains | API JSON v1 et interface humaine sur le même historique et les mêmes règles d’accès. Les états de tâche et les positions confirmées sont consultables par les personnes autorisées. | Comparer les états et attributions des deux interfaces. |
| III. Sécurité | Identité existante, délégations brèves, droits vivants, filtrage en entrée, infrastructure Formance. | Valider l’émetteur, les accès des agents, la frontière de données et les secrets fictifs. |
| IV. Tests d’abord | Tests de transitions, concurrence, rattrapage, panne et révocation avant le code. | Observer l’échec attendu, puis le succès et les invariants. |
| V. Observabilité | Traces et métriques pour le service, le client, le parcours web et le stockage. Mesurer les durées d’acquisition et de transaction, la contention, les échecs de stockage, les attentes et les sauvegardes avec des dimensions bornées. | Observer les parcours et mettre à jour le guide opérateur dans la PR du comportement. |

Le design satisfait les cinq principes après revue du modèle et des contrats. Les preuves de
déploiement restent à produire lors de la recette. Les métriques omettent les identités,
titres, ID d’incident, chemins libres et valeurs soumises. Les journaux d’audit attribués
sont distincts des signaux opérationnels et restent sous contrôle Formance.

## Project Structure

### Documentation (this feature)

```text
specs/001-incident-coordination/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── http-v1.md
│   ├── clients.md
│   └── storage.md
└── tasks.md              # Phase suivante avec speckit-tasks
```

### Source Code (repository root)

```text
cmd/coord-server/         # service, interface web et migrations
cmd/coord/                # CLI partagé
internal/coord/           # cas d’usage, accès et transactions
internal/httpapi/         # API et pages HTML
internal/identity/        # OIDC, sessions et délégations
internal/publish/         # validation et détection locale
docs/                    # contrats publiés, exploitation et restauration
tests/integration/       # fichiers SQLite isolés et identité de test
```

**Structure Decision** — Un module Go et un service déployable. Une seule implémentation des
cas d’usage sert le navigateur et le CLI. La base fournit les lectures durables. Le service
gère les abonnements en mémoire. L’expiration se calcule à la lecture ou pendant une mutation,
sans processus dédié.

## Ordre de mise en œuvre

1. L’équipe écrit les tests SQLite avant le portage. Elle adapte les bancs qui dépendent
   de verrous, du listener ou des utilitaires PostgreSQL, et conserve les critères
   d’acceptation de la spécification.
2. L’équipe porte le démarrage, la configuration, le schéma et les migrations dans
   `cmd/coord-server`. Elle utilise une filiation de migrations SQLite propre et vérifie
   le comportement d’une migration interrompue et d’un redémarrage.
3. L’équipe porte les transactions dans `internal/coord` et `internal/identity`. Elle
   préserve les contraintes, les écritures atomiques, les formes publiques des curseurs
   et les vérifications de droit. Les paramètres SQL numérotés suivent le binding SQLite.
4. L’équipe porte les attentes et le réveil après commit des mutations et des révocations.
   Elle adapte les sondes et la télémétrie, puis retire pgx et les scripts de recette
   PostgreSQL de la livraison SQLite.
5. L’équipe livre la sauvegarde, la restauration et le guide opérateur avec le code.
   L’exploitation vérifie l’inventaire PostgreSQL, le volume, les limites de reprise et
   les critères de la [recette SQLite](quickstart.md) avant la bascule. En présence de
   données à conserver, un plan de transfert et de retour précède la bascule.

Le prochain passage de `speckit-tasks` ajoute le lot SQLite à l’historique des tâches
PostgreSQL. La recette Formance doit s’exécuter contre la livraison SQLite.

## Complexity Tracking

Aucune dérogation. Les dépendances et les mécanismes de concurrence sont motivés dans
[research.md](research.md).
