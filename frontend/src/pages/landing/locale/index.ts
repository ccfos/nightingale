import zh_CN from './zh_CN';
import en_US from './en_US';
import zh_HK from './zh_HK';
import ja_JP from './ja_JP';
import ru_RU from './ru_RU';
import pt_BR from './pt_BR';
import es_ES from './es_ES';
import id_ID from './id_ID';
import ko_KR from './ko_KR';
import fr_FR from './fr_FR';
import cockpit from './cockpit';

const resources = {
  'n9e-landing': {
    zh_CN: { ...zh_CN, cockpit: cockpit.zh_CN },
    en_US: { ...en_US, cockpit: cockpit.en_US },
    zh_HK: { ...zh_HK, cockpit: cockpit.zh_HK },
    ja_JP,
    ru_RU,
    pt_BR,
    es_ES,
    id_ID,
    ko_KR,
    fr_FR,
  },
};

export default resources;
