# Contrat d’exploitation SQLite prévu

## Configuration et cycle de vie

- `coord-server serve --config <fichier>` lit un `database_path` TOML absolu dans un
  répertoire privé préparé par l’opérateur. Le répertoire et ses fichiers sont accessibles
  au compte de service et aux opérateurs autorisés. Le volume est persistant, chiffré et
  contrôlé par Formance, dans un domaine de panne distinct de la production surveillée.
- Le volume présente un système de fichiers local à un seul hôte actif. Le déploiement
  réalise l’arrêt de l’ancienne instance avant le démarrage de la suivante. Sur ce volume,
  le processus détient un verrou exclusif de répertoire pendant toute son utilisation de
  la base. Un second démarrage échoue avant de modifier la base.
- L’opérateur initialise explicitement une base neuve avec
  `coord-server init-db --config <fichier>`. Le déploiement vérifie que le volume
  attendu est monté et `serve` exige une base existante. Si la base manque,
  l’opérateur déclenche la restauration. La sonde `/_healthcheck` vérifie le stockage
  SQLite et le réveil local, exposés sous les clés `sqlite` et `wakeups`. La vérification
  du stockage effectue une lecture du schéma. Les sondes et diagnostics omettent les
  chemins privés et les charges utiles.
- Le fichier principal et ses fichiers `-wal` et `-shm` restent dans le même répertoire
  pendant l’usage. L’opérateur surveille l’espace libre, la contention et l’âge du dernier
  instantané vérifié. Le service borne l’attente d’un verrou ou de sa connexion d’écriture
  et répond par l’erreur temporaire du contrat HTTP si ce délai est épuisé.

## Sauvegarde et restauration

1. L’opérateur lance `coord-server backup --config <fichier>` pendant que le service
   tourne. Sous Linux et macOS, il peut aussi envoyer `SIGUSR1` au processus actif.
   La sauvegarde vise le répertoire privé configuré par `backup_directory` et utilise l’API de
   sauvegarde SQLite, accepte une seule sauvegarde à la fois, borne la durée de
   l’essai. La dernière sauvegarde valide est conservée si l’opération échoue.
   Seul Linux avec `openat2` nettoie automatiquement les anciennes préparations.
2. Le service vérifie le schéma, l’intégrité et les clés étrangères, puis synchronise
   l’instantané avant sa publication. L’opérateur conserve l’instantané et son empreinte
   sur stockage chiffré dans un domaine de panne distinct. Il consigne l’heure de fin
   et les vérifications, sans contenu d’incident.
3. L’opérateur restaure une copie dans un répertoire isolé et vérifie l’empreinte,
   l’intégrité et les données attendues à la borne de sauvegarde. Avant de promouvoir
   la copie, il invalide les sessions et délégations restaurées selon la procédure
   d’exploitation. Il vérifie les droits d’espace auprès de leur responsable et
   applique les retraits intervenus depuis l’instantané avant de rouvrir l’accès.
4. L’opérateur arrête le service avant de promouvoir la copie restaurée. Il conserve
   le répertoire précédent pour le retour et démarre sur le répertoire restauré avec
   ses propres fichiers SQLite. Il vérifie la disponibilité et la reprise avant
   l’ouverture aux participants. Ceux-ci ouvrent une nouvelle session et repartent
   de la position confirmée restaurée. Les agents abandonnent leurs curseurs locaux,
   réservations mémorisées et tentatives en attente. Les participants rapprochent les
   actions externes des entrées effectivement restaurées avant de rejouer une action.

Le redémarrage sur le volume sain récupère les commits confirmés. Après perte du volume,
les écritures postérieures à l’instantané peuvent manquer. L’exploitation valide la
fréquence de sauvegarde et le temps de reprise avant de traiter des données réelles.
