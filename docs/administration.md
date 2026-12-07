# Administration

L’exploitant désigne dans la configuration le sujet OIDC de l’administrateur qui
amorcera l’espace. L’émetteur est celui du service. Le sujet est l’identifiant stable
fourni par l’émetteur.

```toml
[bootstrap]
subject = "sujet-oidc-de-l-administrateur"
space_id = "incidents"
space_name = "Incidents"
```

1. L’exploitant ajoute le bloc à la fin de la configuration du service. Choisir un
   identifiant de 1 à 128 caractères parmi les lettres ASCII, chiffres, tirets et
   traits de soulignement. Le service vérifie l’identifiant et filtre les secrets dans
   l’identifiant et le nom avant le démarrage.
2. L’administrateur désigné se connecte avec son identité d’entreprise. Ce premier
   accès crée l’espace, lui accorde les droits initiaux et écrit l’audit
   `space_bootstrap` avec son identité. Si l’espace existe déjà, la connexion le
   laisse en l’état, y compris si ses droits ont changé.
3. L’administrateur vérifie que l’espace est visible puis attribue les autres accès
   depuis la vue de l’espace ou le [contrat des droits](../specs/001-incident-coordination/contracts/http-v1.md).
   L’exploitant peut retirer le bloc après l’amorçage. Lors de la restauration
   d’une installation déjà amorcée, il retire `[bootstrap]` de la configuration de
   la copie avant son premier démarrage et le garde désactivé lors de la promotion.
   Une connexion avec un instantané antérieur à la création de l’espace pourrait
   sinon le recréer et accorder les droits initiaux. [Procédure de restauration](exploitation.md#restaurer-et-vérifier)
