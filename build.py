#!/usr/bin/env python3
"""Generates XDL.unsigned.shortcut. Sign it on a Mac with ./sign.sh."""
import plistlib
import uuid
from pathlib import Path

NAME = "XDL"
API = "https://api.fxtwitter.com/status/"
ID_PATTERN = r"(?<=/status/)\d+"

actions = []


def new_id():
    return str(uuid.uuid4()).upper()


def add(kind, **params):
    """Append an action and return a reference to its output."""
    uid = new_id()
    actions.append({
        "WFWorkflowActionIdentifier": f"is.workflow.actions.{kind}",
        "WFWorkflowActionParameters": {"UUID": uid, **params},
    })
    return {"Type": "ActionOutput", "OutputUUID": uid, "OutputName": kind}


def var(name):
    return {"Type": "Variable", "VariableName": name}


def ref(value):
    return {"Value": value, "WFSerializationType": "WFTextTokenAttachment"}


def text(*parts):
    """Build a string mixing literals and references."""
    string, attachments = "", {}
    for part in parts:
        if isinstance(part, str):
            string += part
        else:
            attachments[f"{{{len(string)}, 1}}"] = part
            string += "\ufffc"
    return {
        "Value": {"string": string, "attachmentsByRange": attachments},
        "WFSerializationType": "WFTextTokenString",
    }


class Block:
    """Control flow: `with` emits the start and end actions."""

    def __init__(self, kind, **params):
        self.kind, self.params, self.group = kind, params, new_id()

    def _mark(self, mode, **params):
        return add(self.kind, GroupingIdentifier=self.group,
                   WFControlFlowMode=mode, **params)

    def __enter__(self):
        self._mark(0, **self.params)
        return self

    def otherwise(self):
        self._mark(1)

    def __exit__(self, *exc):
        self.result = self._mark(2)


def if_has_value(value):
    return Block("conditional", WFCondition=100,
                 WFInput={"Type": "Variable", "Variable": ref(value)})


def for_each(value):
    return Block("repeat.each", WFInput=ref(value))


def get_key(value, key):
    return add("getvalueforkey", WFInput=ref(value),
               WFGetDictionaryValueType="Value", WFDictionaryKey=key)


def match(value, *pattern):
    return add("text.match", text=text(value), WFMatchTextPattern=text(*pattern),
               WFMatchTextCaseSensitive=False)


def first(value):
    return add("getitemfromlist", WFInput=ref(value), WFItemSpecifier="First Item")


def set_var(name, value):
    add("setvariable", WFVariableName=name, WFInput=ref(value))


def alert(title, message):
    add("alert", WFAlertActionTitle=title, WFAlertActionMessage=message,
        WFAlertActionCancelButtonShown=False)


def save(url):
    video = add("downloadurl", WFURL=text(url))
    add("savetocameraroll", WFInput=ref(video))
    add("notification", WFNotificationActionTitle=NAME,
        WFNotificationActionBody="Saved to Photos", WFNotificationActionSound=False)


# --- The shortcut itself ---------------------------------------------------

link = add("gettext", WFTextActionText=text({"Type": "ExtensionInput"}))
post_id = first(match(link, ID_PATTERN))

with if_has_value(post_id) as has_id:
    response = add("downloadurl", WFURL=text(API, post_id))
    post = add("detect.dictionary", WFInput=ref(response))

    # Use the post's own videos, or else those of the post it quotes.
    own = get_key(post, "tweet.media.videos")
    with if_has_value(own) as has_own:
        set_var("Videos", own)
        has_own.otherwise()
        set_var("Videos", get_key(post, "tweet.quote.media.videos"))

    with if_has_value(var("Videos")) as has_videos:
        # The API's "url" is already the highest-bitrate MP4 (GIFs included).
        with for_each(var("Videos")):
            save(get_key(var("Repeat Item"), "url"))

        has_videos.otherwise()
        alert("No video found", "The post has no video, or it is private, "
              "deleted or age-restricted.")

    has_id.otherwise()
    alert("Not a post link", "Share a post from X, or copy its link first.")

# --- Write it out ----------------------------------------------------------

workflow = {
    "WFWorkflowName": NAME,
    "WFWorkflowActions": actions,
    "WFWorkflowClientVersion": "2605.0.5",
    "WFWorkflowMinimumClientVersion": 900,
    "WFWorkflowMinimumClientVersionString": "900",
    "WFWorkflowIcon": {"WFWorkflowIconStartColor": 463140863,
                       "WFWorkflowIconGlyphNumber": 59511},
    "WFWorkflowTypes": ["ActionExtension"],
    "WFWorkflowInputContentItemClasses": ["WFURLContentItem", "WFStringContentItem"],
    "WFWorkflowOutputContentItemClasses": [],
    "WFWorkflowImportQuestions": [],
    "WFWorkflowHasShortcutInputVariables": True,
    "WFWorkflowHasOutputFallback": False,
    "WFWorkflowNoInputBehavior": {"Name": "WFWorkflowNoInputBehaviorGetClipboard",
                                  "Parameters": {}},
}

if __name__ == "__main__":
    out = Path(__file__).with_name(f"{NAME}.unsigned.shortcut")
    out.write_bytes(plistlib.dumps(workflow, fmt=plistlib.FMT_BINARY))
    print(f"Wrote {out.name} ({len(actions)} actions)")
