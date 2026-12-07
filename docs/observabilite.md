# Observabilité

Le service exporte en option vers un collecteur OTLP HTTPS contrôlé par Formance.
Les signaux applicatifs utilisent `coord.operation.duration` et
`coord.operation.total`, avec des dimensions bornées par composant et résultat.
Les requêtes PostgreSQL produisent le même couple compteur et durée. Les attributs
n’incluent ni identifiants d’incident, ni paramètres SQL, ni charges utiles.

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
