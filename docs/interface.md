# Interface web

La page d’accueil affiche les espaces accessibles. Ouvrez un fil pour consulter les
messages, leurs auteurs et les personnes qu’un agent représente. La chronologie relie
les résultats aux actions et les réponses aux messages d’origine. Les positions et
l’état des tâches sont également visibles.

Les personnes avec droit d’écriture peuvent ouvrir un fil, publier, répondre et créer
une piste. Le contenu du fil s’affiche en texte. Les opérations du navigateur passent
par l’API v1 avec la session OIDC et la protection CSRF.

Sur l’accueil, changer ou désélectionner l’espace retire aussitôt la liste et les
formulaires de l’espace précédent. À chaque sélection, l’interface relit les droits
d’écriture et d’administration avant d’afficher les commandes de l’espace choisi.
Une opération déjà envoyée reste liée à l’espace qui était affiché au moment de l’envoi.
Dans un fil ouvert, le navigateur relit l’état des réservations à leur échéance,
même si aucun message n’arrive.

Si le service est temporairement indisponible pendant l’ouverture d’une page,
réessayez dans le navigateur. La session en cours reste utilisable au retour du
service.
