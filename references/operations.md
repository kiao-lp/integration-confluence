---
document:
  status: DRAFT
  role: DERIVED
  provenance: Matrice M1, contrat fournisseur et recettes du paquet.
---

# Opérations Confluence

Un droit M3 associe le reçu approuvé, l’opération, la ressource **exacte** et la connexion. Le propriétaire fixe les valeurs de chaque paramètre fourni avec `parameterValues`. Utiliser les exemples de formes et de requêtes dans [recette.json](../tests/recette.json), le contrat OpenAPI et [le manifeste](../kiao-broker.json). Les recettes rejouent des requêtes historiques déclarées avec des données locales. Les champs publics sont la projection commune retenue. Chaque candidat illustre des variantes bornées d’usages historiques. Les filtres, formats et champs supplémentaires demandent une révision et une recette dédiées.

Les lectures lient la page ou le billet à son espace. Les écritures par ID demandent un compte fournisseur dont les droits d’écriture sont limités à l’espace autorisé. Envoyer le corps storage complet et la version suivante après lecture. Les listes Confluence sont limitées à une page complète et échouent si le fournisseur indique une suite.

| Opération | Usage M1 | Méthode |
| --- | --- | --- |
| `confluence.content.search` | `search` | GET |
| `confluence.space.list` | `space list` | GET |
| `confluence.space.get` | `space get` | GET |
| `confluence.page.list` | `page list` | GET |
| `confluence.page.get` | `page get` | GET |
| `confluence.page.create` | `page create` | POST |
| `confluence.page.edit` | `page edit` | PUT |
| `confluence.blog.list` | `blog list` | GET |
| `confluence.blog.get` | `blog get` | GET |
| `confluence.blog.create` | `blog create` | POST |
| `confluence.blog.edit` | `blog edit` | PUT |
| `confluence.comment.list` | `comment list` | GET |
| `confluence.comment.get` | `comment get` | GET |
| `confluence.comment.create` | `comment create` | POST |
| `confluence.comment.edit` | `comment edit` | PUT |
| `confluence.label.list` | `label list` | GET |
| `confluence.label.add` | `label add` | POST |
| `confluence.attachment.list` | `attachment list` | GET |
| `confluence.attachment.get` | `attachment get` | GET |
| `confluence.folder.get` | `api GET /wiki/api/v2/folders/{id}` | GET |
| `confluence.page.versions` | `api GET /wiki/api/v2/pages/{id}/versions` | GET |
| `confluence.task.update` | `api PUT /wiki/api/v2/tasks/{id}` | PUT |

## Usages M1 en attente

| Opération attendue | Dépendance |
| --- | --- |
| `confluence.page.children` | Le rattachement doit être prouvé côté worker et lié à la requête. M3 ne compose pas les appels de contrôle. La liste des enfants directs ne donne pas le spaceId de chaque élément. |
| `confluence.label.remove` | Le fournisseur confirme la mutation sans corps JSON. M3 renverrait un échec après la mutation. |
| `confluence.comment.create_inline` | L’ancre doit rester liée à la version lue. M3 ne peut exécuter cette vérification avant la création. |
| `confluence.content.property.get` | La valeur JSON dépend de la propriété. Une projection exige un schéma métier approuvé par clé. |

[API fournisseur](https://developer.atlassian.com/cloud/confluence/rest/v2/)

## Vérifier le dépôt

Depuis un clone de ce dépôt, exécuter `tests/verify.sh REPERTOIRE_WORKER_M3`.
Le worker de référence est au commit `4c88a6b734891711633d38757a6f0a1493079eaa`.
La recette HTTPS rejoue l’ancienne requête déclarée, puis vérifie le client et le vrai courtier sur un socket Unix. Pour exécuter aussi les exemples dans une carte AI Codex et une carte System Script, fournir l’image M3 par digest dans `KIAO_TEST_BROKER_IMAGE`.
L’inférence Codex utilise un témoin local.

Pour vérifier l’installation indépendante dans Codex et Claude, exécuter `tests/verify-apm.sh "$(pwd)" "$(command -v apm)"` avec APM 0.39.1.
