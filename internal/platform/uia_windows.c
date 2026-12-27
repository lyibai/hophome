/* 焦点是不是在能打字的地方：平板上据此自动弹出键盘 */
#define COBJMACROS
#define INITGUID
#include <windows.h>
#include <initguid.h>
#include <uiautomationclient.h>
#include "plat.h"
int or_text_focus(void) {
  static __thread IUIAutomation *a; static __thread int tried; int r = -1;
  if (!tried) { tried = 1; CoInitializeEx(NULL, COINIT_MULTITHREADED); if (FAILED(CoCreateInstance(&CLSID_CUIAutomation, NULL, CLSCTX_INPROC_SERVER, &IID_IUIAutomation, (void **)&a))) a = NULL; }
  IUIAutomationElement *e = NULL; if (!a || FAILED(IUIAutomation_GetFocusedElement(a, &e)) || !e) return -1;
  CONTROLTYPEID t = 0; BOOL en = 0; IUIAutomationElement_get_CurrentControlType(e, &t); IUIAutomationElement_get_CurrentIsEnabled(e, &en);
  IUIAutomationValuePattern *v = NULL; BOOL ro = 0; int hasv = 0; if (SUCCEEDED(IUIAutomationElement_GetCurrentPatternAs(e, UIA_ValuePatternId, &IID_IUIAutomationValuePattern, (void **)&v)) && v) { hasv = SUCCEEDED(IUIAutomationValuePattern_get_CurrentIsReadOnly(v, &ro)); IUIAutomationValuePattern_Release(v); }
  if (t == UIA_EditControlTypeId || t == UIA_ComboBoxControlTypeId || t == UIA_SpinnerControlTypeId) r = en && !(hasv && ro);
  else if (t == UIA_DocumentControlTypeId) r = hasv ? !ro : -1; /* 网页正文是只读的文档；Word、记事本能写 */
  else { GUITHREADINFO g; memset(&g, 0, sizeof g); g.cbSize = sizeof g; r = GetGUIThreadInfo(0, &g) && g.hwndCaret ? 1 : 0; } /* 命令行、自绘的编辑器：看有没有输入光标 */
  IUIAutomationElement_Release(e); return r;
}
