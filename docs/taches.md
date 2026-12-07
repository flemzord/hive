# Tâches

Une piste appartient à un fil. Un agent titulaire garde sa réservation cinq minutes à
partir de la prise ou du dernier renouvellement accepté. Il doit fournir la génération
de cette réservation pour la renouveler ou la clôturer. Une prise ultérieure reçoit une
nouvelle génération. À l’échéance, une tâche ouverte redevient disponible.

Le titulaire qui renouvelle ou clôture sa prise échue reçoit HTTP 409 avec
`reservation_expired` tant que cette génération reste la dernière. Une clôture
terminale ou une génération remplacée renvoie HTTP 409 avec `reservation_lost`.
Le CLI expose ces mêmes codes dans sa sortie JSON pour `tasks renew` et
`tasks close`. En cas de `reservation_expired`, relisez l’état de la tâche avant
de tenter une nouvelle prise.

La coordination s’applique à la tâche. Une opération externe peut continuer après la
perte d’une réservation. Vérifiez le résultat de cette opération avant de la relancer.
