export function rerunPayload(originalInstructions, instructions) {
  return instructions === (originalInstructions || "") ? {} : { taskInstructions: instructions };
}
