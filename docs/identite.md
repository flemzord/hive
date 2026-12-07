# Identité

Enregistrez le service comme client OIDC public avec Authorization Code et PKCE.
Utilisez `https://<origine>/auth/callback` comme URL de redirection. Une personne est
reconnue par l’émetteur et le sujet de son identité. Les droits d’espace déterminent
l’accès après connexion.

Le CLI demande l’approbation du terminal dans le navigateur. La délégation vise un
espace et expire après 15 minutes. L’agent réutilise un profil approuvé lors de sa
prochaine demande. Une personne peut consulter et révoquer ses délégations sur
`/delegations`. Utilisez le CLI dans un environnement approuvé, sous le même
compte local pour `auth start`, `auth finish` et les commandes suivantes.

| Système | Stockage du profil |
| --- | --- |
| Linux | Répertoire privé `XDG_RUNTIME_DIR` sur `tmpfs`. |
| macOS | Trousseau par défaut du compte, déverrouillé. macOS peut demander une autorisation, notamment après une recompilation. Utilisez le même binaire, installé à un chemin stable, pour toutes les commandes du profil. |
| Windows | Gestionnaire d’identification Windows, pour la session locale. |

Le trousseau macOS peut garder un profil entre redémarrages. La durée du jeton
ne change pas. Si le stockage protégé n’est pas accessible, le CLI renvoie
`secure_runtime_required`.

Une session humaine peut aussi consulter et révoquer ses propres délégations
avec l’[API JSON v1](../specs/001-incident-coordination/contracts/http-v1.md#identité).
La révocation est idempotente et la session conserve sa protection CSRF.
