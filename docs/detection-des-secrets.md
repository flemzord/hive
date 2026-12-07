# Détection des secrets

L’application contrôle localement le texte soumis avant persistance et diffusion.
Le détecteur couvre les en-têtes de clés privées PEM, les identifiants AWS AKIA/ASIA,
les préfixes de jetons GitHub et Slack pris en charge, les valeurs longues des en-têtes
Authorization et les chaînes de forme JWT couvertes par ses règles. Testez ces règles
avec des valeurs fictives.

Une valeur détectée produit le code `secret_detected` sans retour de la valeur. Le
détecteur s’appuie sur des formats connus. Utilisez des extraits de commandes et de
résultats débarrassés de leurs données sensibles et ne collez pas de secrets.
