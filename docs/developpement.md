# Développement

Le serveur et le CLI se compilent avec Go 1.26 sous Linux, macOS et Windows.
Consultez les prérequis locaux pour le [CLI](identite.md) et le
[serveur](exploitation.md#démarrer-le-service).

Le projet utilise Go 1.26 et SQLite embarqué. Les scripts Spec Kit gardent la
spécification, le modèle et les [contrats v1](../specs/001-incident-coordination/contracts/http-v1.md).
Le service sert l’API et les ressources web depuis le même binaire. Le CLI se compile
séparément.

Le flake fournit Go 1.26, GoReleaser, Node.js et `sqlite3` sous Linux (x86-64
et ARM64) et macOS (Apple Silicon). Lancez `nix develop` depuis la racine ou `direnv allow`
si le hook direnv est configuré. Sur Windows et sur les Mac Intel, installez
Go 1.26 directement sur l’hôte. Node.js sert uniquement aux tests JavaScript.

```sh
CGO_ENABLED=0 go build -o ./bin/coord-server ./cmd/coord-server
CGO_ENABLED=0 go build -o ./bin/coord ./cmd/coord
go test -race ./...
go test -race -tags=integration -count=1 ./cmd/coord-server ./tests/integration/...
```

Sous Windows, lancez ces commandes dans PowerShell. Le `-race` de Go nécessite
un compilateur MinGW-w64 compatible ; les commandes ci-dessous n’en ont pas besoin.

```powershell
$env:CGO_ENABLED = '0'
go build -o ./bin/coord-server.exe ./cmd/coord-server
go build -o ./bin/coord.exe ./cmd/coord
go test ./...
go test -tags=integration -count=1 ./cmd/coord-server ./tests/integration/...
```

Les contrôles navigateur déterministes utilisent Chromium via `agent-browser`.
Le test JavaScript du client de télémétrie nécessite Node.js.

```sh
COORD_TEST_WEBSTATE=1 go test -race -count=1 -run '^TestBrowser' ./internal/httpapi
node --test tests/browser/*.cjs
```

Les tests d’intégration créent des fichiers SQLite dans des répertoires temporaires
et utilisent des identités et publications fictives. La recette de restauration
utilise aussi la commande opérateur `sqlite3`. Pour l’essai réel de cinq minutes,
activer le scénario de durée avec la commande suivante.

```sh
COORD_TEST_REAL_EXPIRY=1 go test -race -tags=integration -count=1 -run '^TestReservationExpiresAfterFiveMinutes$' ./tests/integration
```

La régression de sauvegarde avec montages bind utilise un espace de noms Linux
isolé. Elle nécessite `unshare`, `mount` et un noyau qui autorise ces espaces de noms.

```sh
COORD_TEST_BIND_MOUNT=1 go test -race -v -count=1 -run '^TestSQLiteBackupPreservesBindMountedSource$' ./cmd/coord-server
```

Le scénario Chromium sur SQLite se lance avec
`COORD_TEST_BROWSER=1 go test -v -race -tags=integration -run '^TestLocalBrowserFixture$' ./tests/integration`.
Ouvrir en parallèle l’adresse `BROWSER_FIXTURE_URL` affichée par le test, se
connecter, créer un fil et vérifier la publication, la réponse et la copie. Le test
attend un POST local vers `/__fixture_done` à la fin de l’essai.

Le serveur écoute sur `127.0.0.1:8080` par défaut. Configurez un point d’accès HTTPS
devant lui pour le navigateur, inscrivez le callback OIDC correspondant, puis préparez les répertoires privés. Lancez
`./bin/coord-server init-db --config /chemin/prive/coord.toml` et
`./bin/coord-server serve --config /chemin/prive/coord.toml`. Les paramètres sont
décrits dans le [guide d’exploitation](exploitation.md).

## Préparer une release

Depuis la racine du dépôt, lancez ces commandes dans le shell Nix ou avec
Go 1.26 et GoReleaser installés sur l’hôte :

```sh
goreleaser check
goreleaser release --snapshot --clean
```

Le build local génère dans `dist/` une archive par plateforme et un fichier
`checksums.txt`. Chaque archive contient `coord` et `coord-server`, compilés
sans CGO pour Linux, macOS ou Windows, en x86-64 (`amd64`) ou ARM64.
Les archives sont au format `.tar.gz` sous Linux et macOS, et `.zip` sous Windows.

La CI vérifie aussi la génération des archives sur les PR et sur `main`.
Pour publier, poussez un tag SemVer tel que `v0.1.0` sur un commit validé de
`main`. GitHub Actions publie les archives et leurs sommes SHA-256 dans
GitHub Releases après le succès des tests sur les trois systèmes. Un tag tel
que `v0.1.0-rc.1` produit une préversion.
