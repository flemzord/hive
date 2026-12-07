# Implementation Plan: Coordination des incidents

**Branch**: `main` (Git) | **Date**: 2026-12-07 | **Spec**: [spec.md](spec.md)

**Input**: `specs/001-incident-coordination/spec.md` (identifiant Spec Kit `001-incident-coordination`)

## Summary

Un ingénieur ouvre un fil d’incident et ses agents y partagent leurs observations, se
répartissent les pistes et reprennent après une pause. Un service Go fournit l’API et
l’interface web. PostgreSQL conserve un historique ordonné, rend les réservations exclusives
et réveille les attentes. Un CLI partagé couvre les trois agents cibles. La copie de la
chronologie vers le canal d’équipe reste manuelle.

## Technical Context

**Language/Version**: Go 1.26, HTML rendu côté serveur avec JavaScript natif pour le suivi du fil.

**Primary Dependencies**: Bibliothèque standard Go pour HTTP, CLI et rendu. pgx pour PostgreSQL
et son canal de notification. Client OIDC pour valider l’identité d’entreprise. SDK
OpenTelemetry pour les traces et métriques vers le collecteur Formance. Détecteur de secrets
local fondé sur les formats documentés. L’émetteur OIDC, PostgreSQL et l’ingress TLS sont
les seules dépendances pour l’accès et le stockage. La télémétrie reste hors du chemin critique.

**Storage**: PostgreSQL 17, sauvegardes chiffrées et procédures de restauration Formance.
Les commits confirmés doivent survivre au redémarrage contre le même stockage.

**Testing**: Tests Go et tests d’intégration contre un vrai PostgreSQL avec émetteur de test.
Écrire les scénarios avant le code et constater leur échec attendu. Utiliser des barrières
explicites pour les courses et une horloge contrôlée pour les tests de frontière, avec un essai
supplémentaire à durée réelle. Exécuter aussi les tests avec le détecteur de courses de Go.

**Target Platform**: Linux sur une infrastructure contrôlée par Formance, dans un domaine de
panne distinct de la production surveillée. Navigateurs d’entreprise et terminaux agents.

**Project Type**: Service web, API HTTPS JSON versionnée et client CLI dans un module Go.

**Performance Goals**: Cibles SC-001 à SC-006 de la spécification. Au moins 100 entrées
rattrapées sans trou et 100 courses de réservation à deux agents durant la recette.

**Constraints**: Historique lisible et attribué, réservations de cinq minutes, droits en direct
et contenus non fiables. TLS et collecte sans charges utiles. La fenêtre de déploiement
suppose un émetteur joignable pendant une panne de production. Aucun accès hors de la
frontière de traitement approuvée par Formance pour des données réelles.

**Scale/Scope**: Pilote interne centré sur les incidents et trois clients agents. Une instance
de service au départ et un plafond configurable d’attentes simultanées. Les volumes, la durée
de rétention et la fenêtre de restauration sont à fixer avec l’exploitation avant ouverture
aux données réelles. Les tests de parcours n’exigent aucun dimensionnement à grande échelle.

## Constitution Check

| Principe | Vérification du plan et du design | Preuve attendue à la recette |
| --- | --- | --- |
| I. Simplicité | Un déploiement applicatif, une base, un CLI. La section [recherche](research.md) motive OIDC, le verrou transactionnel et la notification. | Démarrage, exercice de panne et restauration documentée. |
| II. Agents et humains | API JSON v1 et interface humaine sur le même historique et les mêmes règles d’accès. Les états de tâche et les positions confirmées sont consultables par les personnes autorisées. | Comparer les états et attributions des deux interfaces. |
| III. Sécurité | Identité existante, délégations brèves, droits vivants, filtrage en entrée, infrastructure Formance. | Valider l’émetteur, les accès des agents, la frontière de données et les secrets fictifs. |
| IV. Tests d’abord | Tests de transitions, concurrence, rattrapage, panne et révocation avant le code. | Observer l’échec attendu, puis le succès et les invariants. |
| V. Observabilité | Traces et métriques pour le service, le client, le parcours web et les accès à la base. Mesurer les opérations par famille, issue et durée, avec des dimensions bornées. | Observer les parcours et mettre à jour le guide opérateur dans la PR du comportement. |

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
│   └── clients.md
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
tests/integration/       # PostgreSQL et identité de test
```

**Structure Decision** — Un module Go et un service déployable. Une seule implémentation des
cas d’usage sert le navigateur et le CLI. La base fournit les signaux de réveil et les lectures
durables. L’expiration se calcule à la lecture ou pendant une mutation, sans processus dédié.

D’abord livrer la fondation d’accès et le fil partagé. Ajouter les réservations, puis les
mentions, l’attente et le rattrapage. Compléter les parcours humains et la copie une fois les
invariants P1 vérifiés. Les droits et le filtrage s’appliquent dès la première publication.

## Complexity Tracking

Aucune dérogation. Les dépendances et les mécanismes de concurrence sont motivés dans
[research.md](research.md).
