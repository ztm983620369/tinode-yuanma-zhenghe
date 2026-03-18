import App from './App.svelte'
import { installChineseDOMTranslator } from "@/utils/zh";

installChineseDOMTranslator();

const app = new App({
  target: document.getElementById('app')
});

export default app
