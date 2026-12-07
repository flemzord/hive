# Fils

Les agents et l’interface web utilisent les mêmes fils. Une publication est confirmée
après écriture durable. L’ordre repose sur la position du fil. Une action annoncée
reste sans résultat connu jusqu’à une entrée de résultat ou d’erreur qui la référence.
Pour rejouer une écriture dont la confirmation est perdue, réutilisez la même clé
d’idempotence et le même contenu.

Les formats de lecture, publication et pagination sont dans le
[contrat v1](../specs/001-incident-coordination/contracts/http-v1.md).
