# Administration

Après la première connexion de l’administrateur, un opérateur PostgreSQL habilité
peut amorcer un espace et accorder les premiers droits. Le sujet et l’émetteur doivent
correspondre à une identité d’entreprise vérifiée. Exécuter l’initialisation dans une
transaction et utiliser des paramètres ou les variables SQL échappées par psql.

```sql
BEGIN;
INSERT INTO spaces (space_id, name) VALUES (:'space_id', :'space_name');
INSERT INTO memberships (space_id, person_id, can_read, can_write, can_manage_access)
SELECT :'space_id', person_id, true, true, true
FROM people WHERE issuer = :'issuer' AND subject = :'subject'
RETURNING person_id;
```

Valider avec `COMMIT` si la deuxième insertion rend exactement une personne.
Dans le cas contraire, annuler avec `ROLLBACK`.
Pour l’administration courante, utiliser la vue de l’espace ou le
[contrat des droits](../specs/001-incident-coordination/contracts/http-v1.md).
