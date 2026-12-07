# Développement

Le serveur et le CLI ciblent Linux. Sur macOS, effectuez les étapes ci-dessous
dans une VM Linux. Le CLI exige un `XDG_RUNTIME_DIR` privé sur `tmpfs` pour
stocker ses identifiants. Le serveur utilise `openat2` pour sécuriser le
nettoyage des sauvegardes interrompues.

Le projet utilise Go 1.26 et SQLite embarqué. Les scripts Spec Kit gardent la
spécification, le modèle et les [contrats v1](../specs/001-incident-coordination/contracts/http-v1.md).
Le service sert l’API et les ressources web depuis le même binaire. Le CLI se compile
séparément.

Sous Linux, avec les flakes Nix activés, lancez `nix develop` depuis la racine pour
disposer de Go 1.26, Node.js et `sqlite3`. Si le hook direnv est déjà configuré
dans votre shell, lancez `direnv allow` une fois pour charger cet environnement
automatiquement à l’entrée dans le dépôt.

```sh
CGO_ENABLED=0 go build -o ./bin/coord-server ./cmd/coord-server
CGO_ENABLED=0 go build -o ./bin/coord ./cmd/coord
go test -race ./...
go test -race -tags=integration -count=1 ./cmd/coord-server ./tests/integration/...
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
