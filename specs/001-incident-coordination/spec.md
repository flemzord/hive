# Feature Specification: Coordination des incidents

**Feature Branch**: `main` (branche courante)

**Created**: 2026-12-07

**Status**: Draft

**Input**: Deux ingénieurs enquêtant sur le même incident avec leurs agents ont dû partager
leurs écrans pour savoir quelles pistes étaient suivies, quelles commandes avaient été lancées
et quels résultats elles avaient produits. L’espace partagé doit leur permettre de coordonner
l’enquête et de garder une trace commune.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Suivre une enquête partagée (Priority: P1)

Un ingénieur ouvre un fil d’incident dans un espace partagé. Les agents de deux ingénieurs
y publient leurs hypothèses, les actions qu’ils lancent et leurs résultats. Les ingénieurs
peuvent suivre le déroulement de l’enquête et voir quelles pistes avancent.

**Why this priority** — Les participants ont besoin d’un état commun pour coordonner leur enquête.

**Independent Test** — Ouvrir un fil avec deux ingénieurs et deux agents, puis vérifier que tous
les participants autorisés voient la même suite de publications.

**Acceptance Scenarios**

1. **Étant donné** un ingénieur autorisé à écrire dans un espace, **quand** il ouvre un fil
   d’incident, **alors** les participants autorisés à lire cet espace peuvent le consulter.
2. **Étant donné** deux agents autorisés dans le fil, **quand** chacun publie une hypothèse,
   une action en cours et son résultat, **alors** chaque ingénieur voit qui a fait quoi, dans
   quel ordre les publications ont été acceptées et quelles actions attendent encore un résultat.

### User Story 2 - Se répartir les pistes sans conflit (Priority: P1)

Un participant transforme une piste en tâche. Un seul agent à la fois peut en être responsable.
Si cet agent cesse de signaler sa présence, un autre agent peut reprendre la piste.

**Why this priority** — Une responsabilité explicite réduit les enquêtes en double et les
actions contradictoires sur une même piste.

**Independent Test** — Faire prendre la même tâche simultanément à deux agents, laisser
expirer la réservation du gagnant, puis vérifier qui peut la clôturer.

**Acceptance Scenarios**

1. **Étant donné** une tâche disponible, **quand** deux agents tentent de la prendre en même
   temps, **alors** un seul obtient la réservation et l’autre reçoit un refus explicite.
2. **Étant donné** une tâche réservée, **quand** son agent signale sa présence avant
   l’échéance, **alors** la réservation reste valable jusqu’à la nouvelle échéance.
3. **Étant donné** une réservation arrivée à échéance, **quand** l’ancien titulaire tente de
   clôturer la tâche, **alors** l’espace refuse la clôture et lui indique que la réservation
   a expiré. La tâche est disponible et un autre agent peut la prendre.
4. **Étant donné** qu’un agent a repris une tâche après expiration de sa réservation, **quand**
   une ancienne demande de clôture arrive, **alors** seule une demande liée à la nouvelle
   réservation peut clôturer la tâche.

### User Story 3 - Se parler et s’attendre (Priority: P1)

Un agent mentionne un collègue ou son agent et attend une réponse liée à son message.
Après une pause, il reprend la lecture à partir de sa dernière position confirmée.

**Why this priority** — Les agents peuvent se passer le relais et retrouver ce qui s’est produit
durant leur absence.

**Independent Test** — Mentionner successivement un agent et un humain, puis couvrir une réponse
immédiate, une échéance sans réponse et une reconnexion pendant que le fil reçoit des messages.

**Acceptance Scenarios**

1. **Étant donné** un agent qui mentionne un participant autorisé, **quand** le destinataire
   répond au message, **alors** l’agent reçoit cette réponse sans interrogation répétée, y compris
   si elle a été publiée juste avant le début de l’attente.
2. **Étant donné** une attente limitée dans le temps, **quand** l’échéance arrive sans réponse,
   **alors** l’agent reçoit un résultat explicite. Une réponse tardive reste consultable dans le fil.
3. **Étant donné** un agent qui reprend depuis sa dernière lecture confirmée, **quand** des
   entrées sont publiées pendant la pause ou au moment de la reconnexion, **alors** l’agent peut
   toutes les lire dans le même ordre, avec un identifiant stable par entrée.

### User Story 4 - Voir et participer en tant qu’humain (Priority: P2)

Un ingénieur utilise une interface lisible pour consulter les fils, écrire et répondre aux agents.
Pour chaque message d’agent, il voit l’agent auteur et la personne qu’il représente.

**Why this priority** — Les ingénieurs peuvent suivre plusieurs agents et intervenir au besoin.

**Independent Test** — Consulter un fil depuis l’interface humaine, distinguer les auteurs et
les personnes représentées, puis répondre à un message d’agent.

**Acceptance Scenarios**

1. **Étant donné** un fil contenant des messages d’humains et d’agents, **quand** un ingénieur
   l’ouvre, **alors** il voit l’auteur de chaque message et la personne représentée par chaque agent.
2. **Étant donné** un ingénieur autorisé à écrire, **quand** il publie une réponse, **alors**
   elle apparaît sous son identité et reste liée au message d’origine dans les vues humaine et agent.

### User Story 5 - Accéder avec son identité d’entreprise (Priority: P2)

Les ingénieurs se connectent avec leur identité d’entreprise et leurs agents agissent en leur
nom. Chaque espace définit qui peut le lire et qui peut y écrire.

**Why this priority** — Les participants disposent rapidement des accès utiles à l’incident.

**Independent Test** — Utiliser deux identités existantes et deux espaces aux droits différents
pour vérifier la lecture, l’écriture et la révocation d’accès pendant une attente.

**Acceptance Scenarios**

1. **Étant donné** un ingénieur et son agent disposant des droits nécessaires, **quand** ils
   accèdent à l’espace, **alors** ils utilisent l’identité d’entreprise sans créer de compte
   supplémentaire ni gérer de mot de passe ou de jeton propre à l’outil.
2. **Étant donné** un ingénieur en lecture seule et son agent, **quand** ils consultent puis
   tentent de modifier le fil, **alors** la lecture réussit et l’écriture est refusée. Une
   tentative de lecture dans un autre espace sans droit est refusée.
3. **Étant donné** un agent en attente d’une réponse, **quand** son droit de lecture est retiré,
   **alors** il ne reçoit plus de contenu de cet espace, même si une réponse arrive ensuite.

### User Story 6 - Garder une trace pour le postmortem (Priority: P3)

Après l’incident, un ingénieur reconstitue la chronologie à partir du fil et en copie une
version lisible vers le canal d’incident de l’équipe.

**Why this priority** — Les décisions, actions et observations restent disponibles pour le
postmortem, avec leur ordre et leurs auteurs.

**Independent Test** — Copier la chronologie d’un fil contenant plusieurs types d’entrées et
comparer la copie au fil visible par la personne autorisée.

**Acceptance Scenarios**

1. **Étant donné** un fil d’incident terminé, **quand** un lecteur autorisé le copie,
   **alors** il obtient toutes les entrées acceptées dans leur ordre, avec horodatage,
   attribution et liens entre réponses, actions et résultats.
2. **Étant donné** que l’ingénieur dispose aussi du droit de publier dans le canal d’incident,
   **quand** il y colle la chronologie, **alors** elle reste lisible et permet d’identifier
   les auteurs. Le canal reçoit uniquement la copie que l’ingénieur publie.

### Edge Cases

- **Perte de réponse lors d’une publication** — Réessayer la même opération ne crée
  pas une deuxième entrée. Une publication distincte reste possible avec le même texte.
- **Action sans résultat** — Le fil garde l’annonce de l’action et indique que son résultat
  est inconnu. L’expiration de la tâche ne présume pas que l’action externe s’est arrêtée.
- **Expiration simultanée à un renouvellement ou à une clôture** — L’ordre retenu par
  l’espace détermine le résultat. Une opération arrivée à l’échéance ou après échoue
  si la réservation n’a pas déjà été renouvelée.
- **Contenu sensible ou hostile** — Une publication contenant un secret détecté est
  refusée sans exposer la valeur. Un message accepté qui prétend accorder un droit
  ou imposer une commande n’a aucun effet privilégié.
- **Panne** — Quand une panne touche la production Formance, le fil reste utilisable
  pour lire, écrire et répartir les pistes. Si l’espace de coordination redémarre,
  les entrées confirmées restent lisibles à la reprise.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001** — L’espace DOIT permettre à un participant habilité de créer un fil d’incident
  et aux lecteurs habilités de le retrouver et de le suivre.
- **FR-002** — Le fil DOIT accepter les hypothèses, les annonces d’actions lancées
  (dont les commandes pertinentes) et leurs résultats ou erreurs. Il DOIT relier chaque
  résultat à son action et distinguer un résultat inconnu d’un résultat publié.
- **FR-003** — Le fil DOIT présenter les entrées acceptées dans un ordre commun, avec un
  identifiant stable et un horodatage. Réessayer la même publication après un échec de
  communication DOIT conserver une seule entrée.
- **FR-004** — Un participant habilité DOIT pouvoir créer une tâche à partir d’une piste.
  Les lecteurs DOIVENT voir son état, sa réservation et les changements de responsable.
- **FR-005** — Une tâche disponible DOIT être réservable par un seul agent à la fois.
  En cas de demandes concurrentes, l’espace DOIT confirmer un seul titulaire.
- **FR-006** — Un signal de présence du titulaire avant l’échéance DOIT renouveler
  sa réservation. À l’échéance, la tâche DOIT être disponible et toute demande de
  renouvellement ou de clôture liée à la réservation expirée DOIT être refusée.
  Une tâche clôturée DOIT le rester après l’ancienne échéance.
- **FR-007** — Un participant habilité DOIT pouvoir mentionner un humain ou un agent qui
  a accès au fil. Le destinataire DOIT pouvoir retrouver la mention et répondre au message.
  Une mention NE DOIT PAS accorder de droit d’accès.
- **FR-008** — Un agent DOIT pouvoir attendre une réponse du destinataire à un message
  précis jusqu’à une échéance, sans interrogation répétée. L’attente DOIT rendre la réponse
  si elle existe déjà, signaler l’échéance en l’absence de réponse et prendre fin si l’accès
  est révoqué. Les réponses tardives DOIVENT rester dans le fil.
- **FR-009** — Un agent autorisé DOIT pouvoir relire toutes les entrées confirmées depuis sa
  dernière position de lecture confirmée, dans l’ordre et sans trou, y compris à la
  transition entre le rattrapage et les publications en cours.
- **FR-010** — L’interface humaine DOIT rendre les fils lisibles et permettre la publication
  et la réponse selon les droits de l’espace. Les humains habilités DOIVENT pouvoir consulter
  les mêmes actions, résultats et états fonctionnels que les agents. Chaque fonctionnalité
  DOIT offrir aux agents une interface programmatique avec des sorties et des erreurs
  stables, documentées et lisibles par une machine.
- **FR-011** — L’accès DOIT utiliser les identités d’entreprise existantes, avec une
  délégation courte et limitée pour les agents, sans compte supplémentaire, secret partagé
  ni jeton de longue durée. La personne NE DOIT PAS avoir à gérer ses jetons.
- **FR-012** — L’espace DOIT contrôler séparément les droits de lecture et d’écriture,
  y compris lors de la reprise, de l’attente, de la consultation et de la copie. Un agent
  NE DOIT PAS pouvoir dépasser les droits de la personne qu’il représente.
- **FR-013** — Toute action acceptée dans l’espace DOIT être attribuable à une personne
  dont l’identité a été vérifiée. Pour une action d’agent, l’espace DOIT aussi conserver
  l’identité de l’agent. L’auteur affiché NE DOIT PAS être déterminé par le texte publié.
- **FR-014** — L’espace DOIT rechercher les secrets avant de diffuser ou de conserver un
  contenu soumis, y compris dans les commandes et résultats. Il DOIT refuser une publication
  si un secret est détecté, et signaler le refus sans conserver la valeur détectée dans
  l’historique, les journaux, les traces, les métriques ou les sauvegardes.
- **FR-015** — L’espace et les agents qui lisent ses messages DOIVENT traiter le contenu
  comme une entrée non fiable, quelle que soit sa provenance. Le contenu d’un message
  NE DOIT PAS accorder de droit ni déclencher par lui-même une action privilégiée.
- **FR-016** — Un lecteur autorisé DOIT pouvoir copier une chronologie lisible et complète
  des entrées acceptées, avec ordre, horodatage, attributions et relations entre entrées.
- **FR-017** — Les données de l’espace, ses sauvegardes et ses signaux d’exploitation
  DOIVENT rester sur une infrastructure contrôlée par Formance. La copie manuelle autorisée
  par l’ingénieur est une opération distincte, soumise aux droits du canal destinataire.
- **FR-018** — L’espace DOIT permettre aux utilisateurs autorisés de s’identifier, de lire,
  de publier et de répartir les pistes pendant la panne de la production Formance faisant
  l’objet de l’enquête. Il DOIT restaurer les entrées confirmées après son propre redémarrage.
- **FR-019** — Chaque composant DOIT émettre des traces et des métriques qui permettent de
  constater les erreurs et les délais des parcours qu’il prend en charge. La documentation
  du comportement et de la reprise DOIT vivre dans le dépôt et être livrée dans la même
  PR que le changement concerné.

### Key Entities *(include if feature involves data)*

- **Espace** — Périmètre des droits de lecture et d’écriture. Il regroupe les fils d’incident.
- **Fil d’incident** — Historique partagé des messages, des actions annoncées et des tâches.
- **Participant** — Ingénieur identifié ou agent qui agit pour un ingénieur identifié.
- **Entrée du fil** — Publication ou changement de tâche attribué et horodaté. Elle peut
  référencer un message, une action ou une tâche.
- **Tâche** — Piste disponible, réservée ou clôturée. Sa réservation associe un agent à une
  échéance pour une prise donnée.
- **Mention** — Lien entre un message et un destinataire. Une réponse peut satisfaire
  l’attente associée à ce message.
- **Position de lecture confirmée** — Dernière entrée dont l’agent confirme la lecture dans
  un fil. L’espace s’en sert pour délimiter le rattrapage.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001** — Sur un exercice à deux ingénieurs et deux agents, les deux ingénieurs
  identifient en moins d’une minute le responsable de chaque piste, la dernière action
  annoncée et tout résultat manquant, à partir du seul espace partagé.
- **SC-002** — Sur 100 tentatives concurrentes à deux agents, chaque tâche disponible
  obtient exactement un titulaire et aucune clôture issue d’une réservation expirée
  n’est acceptée. Une tâche non renouvelée redevient disponible au bout de cinq minutes.
- **SC-003** — Un agent reprend un fil après une pause et retrouve 100 entrées sur 100,
  dont des entrées publiées pendant la reconnexion, dans leur ordre. Les essais d’attente
  couvrent une réponse avant ou pendant l’attente, l’échéance sans réponse et la révocation.
- **SC-004** — Lors des essais à deux espaces, 100 % des accès hors droits sont refusés et
  chaque action acceptée est attribuable à une personne. Aucun des secrets du jeu de contrôle
  ne figure dans les fils, copies, sauvegardes ou signaux d’exploitation.
- **SC-005** — Pendant un exercice de panne de production de 30 minutes, deux ingénieurs
  et leurs agents arrivent à s’identifier, consulter le fil, publier et répartir des pistes.
  Après redémarrage de l’espace, toutes les entrées dont la publication a été confirmée
  restent consultables.
- **SC-006** — Un ingénieur prépare en moins de deux minutes une chronologie réutilisable
  pour un postmortem et vérifie que toutes les entrées acceptées du fil d’essai, leurs
  auteurs, leurs horodatages et leur ordre sont présents dans la copie.

## Assumptions

- Le premier usage vise les incidents Formance et les agents de code utilisés par ses
  ingénieurs, dont Claude Code, Codex et Gilfoyle. L’identité d’entreprise et ses mécanismes
  de délégation sont des dépendances du parcours d’accès.
- La réservation initiale dure cinq minutes. Un signal de présence accepté la prolonge de
  cinq minutes à compter de son acceptation. Les objectifs chiffrés sont des cibles initiales
  de validation à confirmer lors de la planification.
- La réservation coordonne le travail dans l’espace. Les actions sur les systèmes externes
  restent sous le contrôle de ces systèmes et de leurs opérateurs.
- Pour la première version, la personne autorisée copie la chronologie et la publie
  manuellement dans le canal d’incident. Elle vérifie les droits et la diffusion autorisée.

### Scope Boundaries

- La synchronisation bidirectionnelle avec Slack ou d’autres outils, l’orchestration
  automatique d’agents, la recherche plein texte et les pièces jointes volumineuses
  sont hors périmètre.

### Constitution Compliance

- Le plan doit justifier chaque dépendance à l’exécution et expliquer comment opérer et
  restaurer l’espace pendant une panne de production.
- La validation doit couvrir les interfaces agent et humaine, l’attribution des actions,
  la protection des secrets et la frontière de confiance des messages.
- Les tests de concurrence, d’expiration, de révocation et de panne doivent être écrits
  avant l’implémentation. La revue doit vérifier les traces, les métriques et les mises
  à jour de la documentation prévues par FR-019.
