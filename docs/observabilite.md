# Observabilité

Le service exporte en option vers un collecteur OTLP HTTPS contrôlé par Formance.
Les signaux applicatifs utilisent `coord.operation.duration` et
`coord.operation.total`, avec des dimensions bornées par composant et résultat.
Les opérations SQLite utilisent `component=sqlite` avec `operation=acquire`,
`transaction` ou `backup`. Les parcours d’identité utilisent
`identity_acquire` pour l’obtention de la connexion ou de l’écrivain,
`identity_transaction` pour les sessions, l’appairage et les délégations, et
`identity_read` pour la recherche de la session ou de la délégation par empreinte
lors de l’authentification.
Les résultats de stockage incluent la contention, le délai dépassé, le disque
plein et l’erreur d’E/S. Une décision d’accès ou d’appairage attendue figure dans
le résultat HTTP du parcours. `component=wakeups` mesure la lecture différée et
son résultat. Les attributs omettent les identifiants, les chemins, le SQL et le
contenu des requêtes.

Les traces d’exploitation restent distinctes de l’audit d’accès attribué en base.
L’export de télémétrie n’est pas requis pour servir une requête.

Le navigateur envoie la famille du parcours, son résultat et sa durée perçue au
récepteur de même origine `POST /v1/browser-telemetry`. Ce récepteur exige une
session humaine et la protection CSRF. Les familles et résultats sont contrôlés,
la durée est bornée à 120 secondes, et les champs additionnels sont refusés.
Les signaux utilisent `component=browser`. Les envois sont opportunistes. Une
panne réseau qui empêche leur livraison n’interrompt pas le parcours.

Le CLI accepte en option une origine OTLP HTTPS via `COORD_TELEMETRY_URL`.
Il signale l’opération et son issue avec des valeurs bornées. L’export a un délai
court et ne change pas le résultat de la commande.
