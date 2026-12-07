<!--
Sync Impact Report
- Version change: N/A (initial scaffold) -> 1.0.0
- Modified principles: none; initial ratification
- Added principles:
  - I. La simplicité d'abord
  - II. Pensé pour les agents, visible par les humains
  - III. Sécurisé par défaut
  - IV. Tests d'abord et exactitude en concurrence
  - V. Observable et documenté
- Added sections:
  - Contraintes transversales
  - Workflow de livraison
- Removed sections: none
- Follow-up TODOs: none
-->
# Slack Agent Constitution

## Core Principles

### I. La simplicité d'abord

Chaque changement DOIT utiliser le design le plus petit qui répond au besoin vérifié. Les
dépendances à l'exécution DOIVENT rester au strict minimum. L'outil DOIT être simple à opérer,
à diagnostiquer et à restaurer. Le plan de mise en œuvre DOIT identifier et justifier toute
complexité ajoutée, notamment chaque nouveau composant, service ou dépendance à l'exécution.
Une complexité sans justification vérifiable bloque la livraison.

### II. Pensé pour les agents, visible par les humains

Chaque fonctionnalité DOIT être utilisable par un agent au moyen d'une interface programmatique.
Cette interface DOIT produire une sortie stable, documentée et lisible par une machine. Les
personnes DOIVENT pouvoir consulter les actions, résultats et états accessibles aux agents. Le
système NE DOIT PAS conserver d'état fonctionnel réservé aux agents ou invisible aux personnes.
Cette symétrie permet l'automatisation sans retirer aux personnes leur capacité de contrôle.

### III. Sécurisé par défaut

Le système NE DOIT PAS utiliser de secrets partagés ni de jetons à longue durée de vie. Chaque
action DOIT être attribuable à une personne identifiée, y compris lorsqu'un agent exécute l'action
pour elle. Les données DOIVENT rester sur une infrastructure contrôlée par Formance. Tout contenu
écrit par une personne ou un agent DOIT être traité comme une entrée non fiable : il faut le
valider, limiter son autorité et empêcher qu'il soit interprété comme une instruction privilégiée.

### IV. Tests d'abord et exactitude en concurrence

Les tests DOIVENT être écrits avant l'implémentation et échouer pour la raison attendue avant que
le code de production soit ajouté. Le cycle rouge, vert, refactorisation est obligatoire. Tout
comportement qui dépend d'accès concurrents, de reprises, de délais ou de pannes DOIT avoir des
tests qui reproduisent ces conditions et vérifient les invariants attendus. Une hypothèse sur la
concurrence ou la reprise sans test correspondant bloque la livraison.

### V. Observable et documenté

Chaque composant DOIT émettre les traces et les métriques nécessaires pour expliquer son état,
ses erreurs et ses performances en fonctionnement. Les noms, attributs et cardinalités DOIVENT
être définis pour rester exploitables. La documentation DOIT vivre dans le dépôt. Toute PR qui
modifie un comportement DOIT mettre à jour la documentation concernée dans la même PR. Un
changement n'est pas terminé si son fonctionnement ne peut pas être observé ou compris depuis le
dépôt.

## Contraintes transversales

- Les interfaces destinées aux agents DOIVENT avoir un contrat explicite et versionné. Une sortie
  humaine PEUT être ajoutée, mais elle NE DOIT PAS être la seule interface d'une fonctionnalité.
- Les vues humaines DOIVENT exposer la provenance, l'acteur, le statut et le résultat des actions
  des agents sans dépendre d'un accès privilégié à leur état interne.
- Les identités et autorisations DOIVENT être individuelles, à portée minimale et à durée courte.
  Les journaux d'audit DOIVENT relier l'identité de la personne, celle de l'agent et l'action.
- Les données, sauvegardes, journaux et signaux d'observabilité DOIVENT rester dans des systèmes
  contrôlés par Formance. Toute dépendance externe proposée DOIT démontrer cette conformité.
- Les entrées non fiables DOIVENT être validées aux frontières du système. Elles NE DOIVENT PAS
  déterminer directement une commande, une autorisation ou une requête privilégiée.

## Workflow de livraison

1. L'auteur du plan DOIT décrire le besoin vérifié, le plus petit design suffisant, les nouvelles
   dépendances et la justification de toute complexité.
2. L'auteur du changement DOIT ajouter les tests d'acceptation et de régression avant le code, puis
   conserver la preuve que ces tests ont échoué pour la raison attendue.
3. L'auteur du changement DOIT implémenter uniquement ce qui est requis pour rendre les tests
   conformes, puis simplifier le résultat sans affaiblir les garanties.
4. Le reviewer DOIT vérifier les contrats programmatiques, la visibilité humaine, l'attribution,
   les frontières de confiance et les scénarios de concurrence et de panne applicables.
5. L'auteur du changement DOIT inclure dans la même PR la documentation, les traces, les métriques
   et les procédures d'exploitation ou de restauration affectées.
6. Le reviewer NE DOIT PAS approuver une PR tant que les tests requis ne réussissent pas et que les
   écarts à cette constitution ne sont pas supprimés par un amendement ratifié.

## Governance

Cette constitution prime sur toute autre pratique, convention ou instruction du projet. Les plans,
spécifications et PR DOIVENT inclure une vérification explicite de conformité à ses principes. Un
reviewer DOIT refuser tout changement incompatible avec la version ratifiée.

Tout amendement DOIT être proposé dans une PR accompagnée d'une ADR qui décrit le contexte, la
décision, les conséquences et le plan de migration éventuel. L'amendement entre en vigueur
uniquement après l'approbation et la fusion de cette PR. Une exception temporaire n'est pas un
moyen de contourner cette procédure : toute dérogation normative exige un amendement.

La constitution suit le versionnage sémantique :

- MAJOR pour la suppression ou la redéfinition incompatible d'un principe ou d'une règle de
  gouvernance ;
- MINOR pour l'ajout d'un principe, d'une section normative ou d'une extension substantielle ;
- PATCH pour une clarification ou une correction qui ne change pas les obligations.

Chaque amendement DOIT mettre à jour la version et la date de modification. La PR d'amendement
DOIT aussi contrôler les documents du dépôt qui appliquent la constitution et signaler les mises
à jour ou migrations nécessaires.

**Version**: 1.0.0 | **Ratified**: 2026-12-07 | **Last Amended**: 2026-12-07
