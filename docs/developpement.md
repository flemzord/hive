# Développement

Le projet utilise Go 1.26 et PostgreSQL 17. Les scripts Spec Kit gardent la
spécification, le modèle et les [contrats v1](../specs/001-incident-coordination/contracts/http-v1.md).
Le service sert l’API et les ressources web depuis le même binaire. Le CLI se compile
séparément.

```sh
go build -o ./bin/coord-server ./cmd/coord-server
go build -o ./bin/coord ./cmd/coord
go test -race ./...
go test -race -tags=integration -count=1 ./tests/integration/...
```

Les contrôles navigateur déterministes utilisent Chromium via `agent-browser`.
Le test JavaScript du client de télémétrie nécessite Node.js.

```sh
COORD_TEST_WEBSTATE=1 go test -race -count=1 -run 'TestBrowser(UpdatesQuiet|IgnoresOlder|ClearsSecret|ClearsDeselected|ClearsOnlySpace|ScopesMutations)' ./internal/httpapi
node --test tests/browser/*.cjs
```

Le banc d’intégration lit `COORD_TEST_DATABASE_URL`. Utilisez un serveur d’essai dédié
où ce rôle peut créer des schémas temporaires et les supprimer à la fin du test. Les
identités et publications d’essai sont fictives. Pour les intégrations exécutées dans
le package d’identité, utilisez la même variable et incluez les packages avec `./...`.

Le serveur écoute sur `127.0.0.1:8080` par défaut. Configurez un point d’accès HTTPS
devant lui pour le navigateur, inscrivez le callback OIDC correspondant, puis utilisez
`./bin/coord-server serve --config /chemin/prive/coord.toml`. Les paramètres sont
décrits dans le [guide d’exploitation](exploitation.md).
