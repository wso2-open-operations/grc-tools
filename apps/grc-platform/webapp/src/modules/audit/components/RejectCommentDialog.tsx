// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations


import { Button, Dialog, DialogActions, DialogContent, DialogTitle, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";

interface RejectCommentDialogProps {
  open: boolean;
  title: string;
  message: string;
  confirmLabel: string;
  onConfirm: (comment: string) => void;
  onClose: () => void;
}

/**
 * Rejection gate: the reviewer must say what to fix, so the process owner
 * isn't left guessing. Confirm stays disabled until the comment has non-blank
 * text. The body only mounts while open, so the text resets on every open.
 */
export default function RejectCommentDialog(props: RejectCommentDialogProps): JSX.Element {
  return (
    <Dialog open={props.open} onClose={props.onClose} maxWidth="sm" fullWidth>
      <RejectBody {...props} />
    </Dialog>
  );
}

function RejectBody({ title, message, confirmLabel, onConfirm, onClose }: RejectCommentDialogProps): JSX.Element {
  const [comment, setComment] = useState("");
  const trimmed = comment.trim();
  return (
    <>
      <DialogTitle sx={{ fontWeight: 700 }}>{title}</DialogTitle>
      <DialogContent>
        <Typography variant="body2" sx={{ mb: 1.5 }}>{message}</Typography>
        <TextField
          autoFocus
          required
          fullWidth
          multiline
          minRows={3}
          label="Reason for rejection"
          placeholder="Explain what needs to be corrected"
          value={comment}
          onChange={(e) => setComment(e.target.value)}
        />
      </DialogContent>
      <DialogActions sx={{ px: 3, py: 2 }}>
        <Button onClick={onClose} variant="outlined">Cancel</Button>
        <Button
          variant="contained"
          color="error"
          disabled={trimmed === ""}
          onClick={() => {
            onConfirm(trimmed);
            onClose();
          }}
        >
          {confirmLabel}
        </Button>
      </DialogActions>
    </>
  );
}
