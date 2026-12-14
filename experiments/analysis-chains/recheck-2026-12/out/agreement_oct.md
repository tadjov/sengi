# Stem agreement, vocabulary `oct`

87,372 words, df total 2,140,391. Every word fed alone; share weighted by document frequency over (article, field) units. `oct.*` are the October 2026 engines' stored stems (PG 18.1, Elasticsearch 8.12.0, ParadeDB 0.21.5); the others are this run's (PG 18.7, tiger on PG 18.7, Elasticsearch 9.5.5, ParadeDB 0.26.8) and isolated snowballstemmer releases.

Empty or multi-token outputs: 0.

| left | right | words that differ | df-weighted share | most frequent differing words (word: left/right) |
|---|---|---|---|---|
| `pg.english` | `tiger.english` | 0 | 0.000% |  |
| `pg.english` | `es.snowball_english` | 0 | 0.000% |  |
| `pg.english` | `pdb.stemmer_english` | 101 | 0.184% | international: intern/internat, university: univers/universiti, evening: even/evening, organization: organ/organiz, emergency: emerg/emergenc, organizations: organ/organiz |
| `es.snowball_english` | `pdb.stemmer_english` | 101 | 0.184% | international: intern/internat, university: univers/universiti, evening: even/evening, organization: organ/organiz, emergency: emerg/emergenc, organizations: organ/organiz |
| `pdb.stemmer_english` | `snowballstemmer-3.2.1.english` | 0 | 0.000% |  |
| `pg.english` | `snowballstemmer-3.0.1.english` | 84 | 0.126% | university: univers/universiti, evening: even/evening, organization: organ/organiz, emergency: emerg/emergenc, organizations: organ/organiz, organized: organ/organiz |
| `snowballstemmer-3.0.1.english` | `snowballstemmer-3.2.1.english` | 17 | 0.059% | international: intern/internat, internal: intern/internal, interstate: interst/interstat, internationally: intern/internat, internally: intern/internal, interval: interv/interval |
| `oct.pg.snowball_english` | `oct.es.snowball_english` | 10 | 0.077% | added: add/ad, adding: add/ad, ebbing: ebb/eb, erred: err/er, erring: err/er, offing: off/of |
| `oct.pg.snowball_english` | `oct.pdb.stemmer_english` | 10 | 0.077% | added: add/ad, adding: add/ad, ebbing: ebb/eb, erred: err/er, erring: err/er, offing: off/of |
| `oct.pg.snowball_english` | `oct.pystemmer-3.0.0.english` | 84 | 0.126% | university: univers/universiti, evening: even/evening, organization: organ/organiz, emergency: emerg/emergenc, organizations: organ/organiz, organized: organ/organiz |
| `oct.pg.snowball_english` | `pg.english` | 0 | 0.000% |  |
| `oct.es.snowball_english` | `es.snowball_english` | 10 | 0.077% | added: ad/add, adding: ad/add, ebbing: eb/ebb, erred: er/err, erring: er/err, offing: of/off |
| `oct.pdb.stemmer_english` | `pdb.stemmer_english` | 111 | 0.261% | added: ad/add, international: intern/internat, university: univers/universiti, adding: ad/add, evening: even/evening, organization: organ/organiz |

PG 18.7 against ParadeDB 0.26.8, by the Snowball change that separates them:

- after 3.0.1 (2025-10-28 `inter`, 2025-11-06 -eed): 17 words, df 1,260
- by 3.0.0 (2025-03-17 to 2025-05-02): 84 words, df 2,687

Every word where PG 18.7 and ParadeDB 0.26.8 differ (word, PG, ParadeDB, df):

- `international` intern / internat (924)
- `university` univers / universiti (750)
- `evening` even / evening (389)
- `organization` organ / organiz (313)
- `emergency` emerg / emergenc (277)
- `organizations` organ / organiz (213)
- `internal` intern / internal (131)
- `organized` organ / organiz (100)
- `universities` univers / universiti (73)
- `universal` univers / universal (70)
- `interstate` interst / interstat (67)
- `organizers` organ / organiz (56)
- `organic` organ / organic (41)
- `internationally` intern / internat (40)
- `organizing` organ / organiz (29)
- `organize` organ / organiz (28)
- `emergence` emerg / emergenc (27)
- `psychologist` psychologist / psycholog (25)
- `meteorologist` meteorologist / meteorolog (23)
- `vying` vy / vie (23)
- `internally` intern / internal (22)
- `interval` interv / interval (22)
- `organizer` organ / organiz (20)
- `emergencies` emerg / emergenc (14)
- `evenings` even / evening (12)
- `intervals` interv / interval (12)
- `paste` past / paste (12)
- `biologist` biologist / biolog (11)
- `interment` inter / interment (10)
- `organically` organ / organic (10)
- `interfering` interf / interfer (9)
- `lateral` later / lateral (9)
- `internment` intern / internment (8)
- `psychologists` psychologist / psycholog (8)
- `universally` univers / universal (8)
- `cardiologist` cardiologist / cardiolog (7)
- `organisms` organ / organism (7)
- `organizes` organ / organiz (7)
- `ecologist` ecologist / ecolog (6)
- `internationals` intern / internat (6)
- `biologists` biologist / biolog (5)
- `technologists` technologist / technolog (5)
- `archaeologists` archaeologist / archaeolog (4)
- `archeologists` archeologist / archeolog (4)
- `epidemiologist` epidemiologist / epidemiolog (4)
- `meteorologists` meteorologist / meteorolog (4)
- `ophthalmologist` ophthalmologist / ophthalmolog (4)
- `pathologist` pathologist / patholog (4)
- `sociologist` sociologist / sociolog (4)
- `anthropologist` anthropologist / anthropolog (3)
- `archaeologist` archaeologist / archaeolog (3)
- `cardiologists` cardiologist / cardiolog (3)
- `dermatologist` dermatologist / dermatolog (3)
- `ecologists` ecologist / ecolog (3)
- `emergent` emerg / emergent (3)
- `endocrinologist` endocrinologist / endocrinolog (3)
- `geologists` geologist / geolog (3)
- `gynecologist` gynecologist / gynecolog (3)
- `interfered` interf / interfer (3)
- `neurologist` neurologist / neurolog (3)
- `organics` organ / organic (3)
- `organism` organ / organism (3)
- `pathologists` pathologist / patholog (3)
- `apologist` apologist / apolog (2)
- `archeologist` archeologist / archeolog (2)
- `dermatologists` dermatologist / dermatolog (2)
- `geologist` geologist / geolog (2)
- `glaciologists` glaciologist / glaciolog (2)
- `intercity` interc / interciti (2)
- `microbiologist` microbiologist / microbiolog (2)
- `oncologist` oncologist / oncolog (2)
- `radiologist` radiologist / radiolog (2)
- `urologist` urologist / urolog (2)
- `anthropologists` anthropologist / anthropolog (1)
- `apologists` apologist / apolog (1)
- `astrobiologists` astrobiologist / astrobiolog (1)
- `climatologist` climatologist / climatolog (1)
- `climatologists` climatologist / climatolog (1)
- `cosmetologist` cosmetologist / cosmetolog (1)
- `cosmetologists` cosmetologist / cosmetolog (1)
- `cosmologists` cosmologist / cosmolog (1)
- `egyptologists` egyptologist / egyptolog (1)
- `gastroenterologist` gastroenterologist / gastroenterolog (1)
- `genealogist` genealogist / genealog (1)
- `gynaecologist` gynaecologist / gynaecolog (1)
- `internalize` intern / internal (1)
- `internalized` intern / internal (1)
- `internation` intern / internat (1)
- `interstates` interst / interstat (1)
- `microbiologists` microbiologist / microbiolog (1)
- `neurologists` neurologist / neurolog (1)
- `organsiations` organsi / organsiat (1)
- `otolaryngologist` otolaryngologist / otolaryngolog (1)
- `paleoclimatologist` paleoclimatologist / paleoclimatolog (1)
- `pasted` past / paste (1)
- `pyschologist` pyschologist / pyscholog (1)
- `radiologists` radiologist / radiolog (1)
- `sociologists` sociologist / sociolog (1)
- `technologist` technologist / technolog (1)
- `urologists` urologist / urolog (1)
- `volcanologist` volcanologist / volcanolog (1)
