# Compatibilité des agents

Utilisez un espace de recette sans données d’incident réelles. Enregistrez pour chaque
exécution la version de `coord`, l’environnement agent et la destination réseau approuvée.

| Agent | Lieu d’exécution à vérifier |
| --- | --- |
| Claude Code | Le terminal auquel l’outil shell de la session Claude Code a accès. |
| Codex | Le workspace ou le sandbox où la session Codex exécute ses commandes. |
| Gilfoyle | Le runner approuvé qui exécute les commandes de Gilfoyle. |

1. L’opérateur installe le binaire `coord` dans l’environnement de l’agent et vérifie que
   le [stockage protégé des profils](identite.md) est disponible. L’origine HTTPS
   `COORD_URL` doit être accessible dans la politique normale de cet environnement.
2. L’ingénieur ouvre un fil fictif, relève ses identifiants d’espace et de fil puis choisit
   un identifiant de recette inédit pour l’agent. Il lance les commandes ci-dessous depuis
   l’environnement inscrit dans le tableau. La session humaine approuve l’appairage
   dans son navigateur après `auth start`.
3. L’ingénieur compare la publication et la reprise avec l’interface humaine. Il vérifie
   que le fil affiche le bon agent et la personne que cet agent représente, puis révoque
   la délégation de recette.

```sh
export COORD_URL='https://coordination.example.invalid'
export COORD_PROFILE='recette-agent'
export COORD_RECIPE_SPACE='espace-fictif'
export COORD_RECIPE_THREAD='fil-fictif'
export COORD_RECIPE_RUN='identifiant-unique'
export COORD_RECIPE_AGENT='Claude Code'

coord auth start --space "$COORD_RECIPE_SPACE" --agent-name "$COORD_RECIPE_AGENT"
# Approuver le code dans le navigateur, puis continuer.
coord auth finish
coord entries list --thread "$COORD_RECIPE_THREAD"
printf '%s\n' '{"kind":"hypothesis","body":"Hypothèse fictive de compatibilité."}' |
  coord entries post --thread "$COORD_RECIPE_THREAD" --key "$COORD_RECIPE_RUN"
coord resume read --thread "$COORD_RECIPE_THREAD"
# Une fois les entrées traitées, confirmer la dernière position contiguë lue.
coord resume ack --thread "$COORD_RECIPE_THREAD" --through "$COORD_RECIPE_THROUGH"
coord resume read --thread "$COORD_RECIPE_THREAD"
```

Remplacez les exemples de destination et d’identifiants. Pour chaque agent, indiquez
`COORD_RECIPE_AGENT` et un `COORD_PROFILE` distinct. Définissez `COORD_RECIPE_THROUGH`
à la dernière séquence effectivement traitée et vérifiez que la reprise ne la redélivre
pas. Consignez dans [la recette](recette-incidents.md) l’issue du test et la frontière
de traitement approuvée pour l’environnement et le modèle, avant tout usage de données
d’incident réelles.
